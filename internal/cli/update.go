package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/interrupt"
	"github.com/DeM-Conve/project__hl/internal/version"
)

// `hl update` replaces the running hl with a newer build of itself. It touches no homelab and
// no app.

func updateCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "update",
		Aliases: []string{"upgrade"},
		Short:   "Update hl itself",
		Long: `Update hl itself. An hl built from a source checkout runs git pull --ff-only
there, rebuilds with Go and replaces itself; the checkout must be clean, on the
default branch and have an upstream. An hl installed any other way is rebuilt
from the latest release with go install. When anything fails, the hl you have
stays as it is.

Running apps aren't touched: hl up applies what a new hl changes.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return update(cmd.Context())
		},
	}
}

// Tests replace these: the running binary, and the checkout it was built from.
var (
	executable  = os.Executable
	checkoutDir = sourceCheckout
)

// sourceCheckout is the git checkout this hl was built from, "" if none. The compiler records
// each source file's path in the binary, so nothing has to be configured. Release builds are
// made with -trimpath and `go install module@version` builds from the module cache (no .git):
// neither has a checkout.
func sourceCheckout() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok || !filepath.IsAbs(file) {
		return ""
	}
	// <checkout>/internal/cli/update.go
	dir := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil || !slices.Contains(strings.Split(strings.ReplaceAll(string(mod), "\r", ""), "\n"), "module "+defaults.ModulePath) {
		return ""
	}
	if !exists(filepath.Join(dir, ".git")) {
		return ""
	}
	return dir
}

func update(ctx context.Context) error {
	exe, err := executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return fmt.Errorf("can't find the running hl: %w", err)
	}
	if dir := checkoutDir(); dir != "" {
		return updateFromCheckout(ctx, dir, exe)
	}
	return updateFromModule(ctx, exe)
}

// updateFromCheckout pulls the checkout and, when the running hl isn't built from its HEAD,
// rebuilds. A checkout hl shouldn't pull is left as it is, and so is hl.
func updateFromCheckout(ctx context.Context, dir, exe string) error {
	manual := fmt.Sprintf("to build what is there now: cd %s && go build -o %s %s", dir, exe, defaults.MainPackage)
	skip := func(why string) error {
		return withHint(fmt.Errorf("hl not updated: %s %s", dir, why), "sort that out and run `hl update` again; %s", manual)
	}
	git := func(args ...string) (string, error) {
		out, err := run2(ctx, "git", append([]string{"-C", dir}, args...)...)
		return strings.TrimSpace(out), err
	}
	if _, err := exec.LookPath("git"); err != nil {
		return withHint(errors.New("hl not updated: git not found on PATH"), "install git, %s", manual)
	}
	if why := dirty(ctx, dir); why != "" {
		if err := interrupt.Err(ctx); err != nil {
			return err
		}
		return skip("has " + why)
	}
	branch, err := git("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return skip("isn't on a branch")
	}
	remote, err := git("config", "branch."+branch+".remote")
	if err != nil || remote == "" {
		return skip("is on branch " + branch + ", which has no upstream")
	}
	// The remote's default branch, as recorded by the clone.
	def, err := git("symbolic-ref", "--quiet", "--short", "refs/remotes/"+remote+"/HEAD")
	def = strings.TrimPrefix(def, remote+"/")
	if err != nil && slices.Contains(defaults.DefaultBranches, branch) {
		def = branch
	}
	if branch != def {
		return skip("is on branch " + branch + ", not the default branch")
	}

	say("pulling %s", tilde(dir))
	// Whatever the user's git config says: fast-forward only, and no stashing around it.
	pull := exec.Command("git", "-C", dir, "-c", "merge.autoStash=false", "-c", "rebase.autoStash=false",
		"pull", "--ff-only", "--no-rebase")
	pull.Stdout, pull.Stderr = stdout, stderr
	if err := compose.Exec(ctx, pull); err != nil {
		if errors.Is(err, interrupt.ErrInterrupted) {
			return err
		}
		return withHint(fmt.Errorf("hl not updated: %w", err), "git's message is above; fix it in %s and run `hl update` again", dir)
	}
	head, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	old := version.Get()
	// A build from a changed checkout ("-dirty") never matches.
	if old.Commit != "unknown" && strings.HasPrefix(head, old.Commit) {
		say("hl is up to date (commit %s)", old.Commit)
		return nil
	}
	return replace(ctx, exe, manual, false, func(tmp string) *exec.Cmd {
		c := exec.Command("go", "build", "-o", filepath.Join(tmp, "hl"), defaults.MainPackage)
		c.Dir = dir
		return c
	})
}

// updateFromModule is for an hl without a checkout: go install of the latest release (of the
// latest commit while there is none).
func updateFromModule(ctx context.Context, exe string) error {
	pkg := defaults.ModulePath + strings.TrimPrefix(defaults.MainPackage, ".") + "@latest"
	// A local build has no version to compare, and may be newer than any release.
	if version.Kind(version.Get().Version) == version.KindDev {
		return withHint(errors.New("hl not updated: this is a local build and its source checkout can't be found"),
			"build it again from the source, or install the latest: go install %s", pkg)
	}
	return replace(ctx, exe, "or download a release from "+defaults.ReleasesPage, true, func(tmp string) *exec.Cmd {
		c := exec.Command("go", "install", pkg)
		c.Env = append(os.Environ(), "GOBIN="+tmp)
		return c
	})
}

// replace builds a new hl in a folder beside exe, checks that it runs, and renames it over
// exe, so a failure at any step leaves the old binary in place. build is the command that
// writes <tmp>/hl; manual is what else to do when hl can't. With newerOnly the build replaces
// exe only when its version is newer: a local build (Go stamps those with a version too) may
// be ahead of the latest release.
func replace(ctx context.Context, exe, manual string, newerOnly bool, build func(tmp string) *exec.Cmd) error {
	if _, err := exec.LookPath("go"); err != nil {
		return withHint(errors.New("hl not updated: go not found on PATH"), "install Go (https://go.dev/dl/), %s", manual)
	}
	tmp, err := os.MkdirTemp(filepath.Dir(exe), ".hl-update-")
	if err != nil {
		return withHint(fmt.Errorf("hl not updated: %s isn't writable: %w", filepath.Dir(exe), err),
			"install hl in a folder of your own, or build it elsewhere and copy it over %s with sudo", exe)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	say("building hl")
	c := build(tmp)
	c.Stdout, c.Stderr = stdout, stderr
	if err := compose.Exec(ctx, c); err != nil {
		if errors.Is(err, interrupt.ErrInterrupted) {
			return err
		}
		return withHint(fmt.Errorf("hl not updated: %w", err), "the error is above; %s is unchanged", exe)
	}
	next := filepath.Join(tmp, "hl")
	out, err := run2(ctx, next, "--version")
	if err != nil {
		return fmt.Errorf("hl not updated: the new build doesn't run: %w", err)
	}
	// "hl <version> ..."
	got := strings.Fields(out)
	old := version.Get()
	if version.Kind(old.Version) != version.KindDev && len(got) > 1 && got[1] == old.Version {
		say("hl is up to date (%s)", old.Version)
		return nil
	}
	if newerOnly && len(got) > 1 && !version.Newer(got[1], old.Version) {
		say("hl not updated: the latest (%s) isn't newer than this hl (%s)", got[1], old.Version)
		return nil
	}
	if err := os.Rename(next, exe); err != nil {
		return fmt.Errorf("hl not updated: %w", err)
	}
	say("updated %s", tilde(exe))
	say("  from %s", old.String())
	say("  to   %s", strings.TrimSpace(out))
	say("apply it to your running apps: hl up")
	return nil
}
