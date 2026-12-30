package cli

// With push_backups on, hl backup ends by committing the archives in apps/<app>/backups and pushing
// them to the branch's upstream. git runs with the repository's own config: identity, credentials,
// hooks, remote.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/interrupt"
)

// homelabRepo is the homelab's git repository, on a branch with an upstream.
type homelabRepo struct {
	dir string
	env []string
	// The upstream: its tracking ref and short name here, and the remote and ref it stands for.
	tracking, upstream, remote, ref string
}

// pushBackups commits new and deleted archives, and nothing else, and pushes. The backups are
// made already, so a problem is a warning; only an interrupt is an error.
func pushBackups(ctx context.Context, cfg *config.Config) error {
	if !cfg.PushBackups {
		return nil
	}
	repo, err := openHomelabRepo(ctx, cfg)
	var apps []string
	if err == nil {
		apps, err = repo.commitBackups(ctx, cfg)
	}
	if errors.Is(err, interrupt.ErrInterrupted) {
		return err
	}
	if err != nil {
		warn("the backups are made but not committed to git (push_backups is on): %v", err)
		return nil
	}
	if len(apps) > 0 {
		say("%scommitted the backups of %s%s", dim, strings.Join(apps, ", "), reset)
	}
	if err := repo.push(ctx); err != nil {
		warn("the backups are committed but not pushed: %v\nthe commit is waiting in %s; the next hl backup tries again", err, tilde(cfg.Dir))
		return onlyInterrupt(err)
	}
	return nil
}

// openHomelabRepo finds the homelab's repository and checks that hl may commit there now.
func openHomelabRepo(ctx context.Context, cfg *config.Config) (*homelabRepo, error) {
	r := &homelabRepo{dir: cfg.Dir}
	// GIT_DIR and the like, set when hl runs from a git hook, would point git at another repository.
	local, err := r.git(ctx, "rev-parse", "--local-env-vars")
	if err != nil {
		return nil, err
	}
	r.env = gitEnv(strings.Fields(local), stdinTerminal(stdin))

	// The homelab must be the repository itself: in a bigger one (a home folder, say) hl can't
	// know that archives of people's data belong there.
	top, err := r.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	top = strings.TrimSuffix(top, "\n")
	if !sameFolder(top, cfg.Dir) {
		return nil, fmt.Errorf("the homelab is inside a bigger git repository, %s; hl commits only to the homelab's own", tilde(top))
	}

	branch, err := r.git(ctx, "rev-parse", "--symbolic-full-name", "HEAD")
	if err != nil {
		return nil, err
	}
	if branch = strings.TrimSpace(branch); !strings.HasPrefix(branch, "refs/heads/") {
		return nil, errors.New("the repository isn't on a branch")
	}
	info, err := r.git(ctx, "for-each-ref", "--format=%(upstream)%0a%(upstream:short)%0a%(upstream:remotename)%0a%(upstream:remoteref)", branch)
	if err != nil {
		return nil, err
	}
	f := strings.Split(strings.TrimSuffix(info, "\n"), "\n")
	if len(f) != 4 || slices.Contains(f, "") {
		return nil, errors.New("the branch has no upstream; `git push -u origin HEAD` once sets it")
	}
	r.tracking, r.upstream, r.remote, r.ref = f[0], f[1], f[2], f[3]
	if _, err := r.git(ctx, "rev-parse", "--verify", "--quiet", r.tracking); err != nil {
		if onlyInterrupt(err) != nil {
			return nil, err
		}
		return nil, fmt.Errorf("the upstream %s isn't known here; run `git fetch`", r.upstream)
	}

	// A commit in the middle of these is refused or ends the operation, and `git merge --abort`
	// deletes files that were staged meanwhile: the archives.
	args := []string{"rev-parse"}
	for _, s := range defaults.GitInProgress {
		args = append(args, "--git-path", s)
	}
	paths, err := r.git(ctx, args...)
	if err != nil {
		return nil, err
	}
	for _, p := range strings.Split(strings.TrimSuffix(paths, "\n"), "\n") {
		if !filepath.IsAbs(p) {
			p = filepath.Join(cfg.Dir, p)
		}
		if _, err := os.Lstat(p); err == nil {
			return nil, fmt.Errorf("a merge, rebase, cherry-pick or revert is in progress (%s); finish it first", filepath.Base(p))
		}
	}
	return r, nil
}

// commitBackups commits the changed archives and returns the apps they are of. What else is
// staged stays staged and out of the commit.
func (r *homelabRepo) commitBackups(ctx context.Context, cfg *config.Config) (apps []string, err error) {
	args := []string{"status", "--porcelain", "-z", "--no-renames", "--untracked-files=all", "--"}
	n := len(args)
	for _, name := range cfg.Names() {
		if !cfg.HomeTaken(name) { // else apps/<name> is the app's own folder
			dir := defaults.AppsDir + "/" + name + "/" + defaults.BackupsDir + "/"
			args = append(args, ":(glob)"+dir+defaults.BackupArchives, ":(exclude,glob)"+dir+defaults.BackupColdCopies)
		}
	}
	if len(args) == n {
		return nil, nil // without a path, status would list everything
	}
	out, err := r.git(ctx, args...)
	if err != nil {
		return nil, err
	}
	var add, commit []string
	for _, e := range strings.Split(out, "\x00") {
		if len(e) < 4 {
			continue
		}
		state, file := e[:2], e[3:]
		if path.Base(path.Dir(file)) != defaults.BackupsDir {
			continue // in a folder named like an archive
		}
		if state[1] != ' ' { // else it is staged as it is; git add fails on a staged deletion
			add = append(add, file)
		}
		if state == "AD" {
			continue // staged but never committed, and gone: nothing to commit
		}
		commit = append(commit, file)
		if app := strings.Split(file, "/")[1]; !slices.Contains(apps, app) {
			apps = append(apps, app)
		}
	}
	if len(add) > 0 {
		defer func() {
			if err != nil {
				// Not left staged: a later `git reset --hard` or `git merge --abort` would delete them.
				_, _ = r.git(context.WithoutCancel(ctx), append([]string{"--literal-pathspecs", "reset", "--quiet", "--"}, add...)...)
			}
		}()
		if _, err := r.git(ctx, append([]string{"--literal-pathspecs", "add", "--all", "--"}, add...)...); err != nil {
			return nil, err
		}
	}
	if len(commit) == 0 {
		return nil, nil
	}
	slices.Sort(apps)
	_, err = r.git(ctx, append([]string{"--literal-pathspecs", "commit", "--quiet", "--only",
		"--message", defaults.BackupCommitPrefix + strings.Join(apps, ", "), "--"}, commit...)...)
	return apps, err
}

// push sends hl's waiting commits to the upstream, unless commits of the user's would go too.
func (r *homelabRepo) push(ctx context.Context) error {
	head, err := r.git(ctx, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	head = strings.TrimSpace(head) // pushed by its hash: what was checked is what goes
	waiting := r.tracking + ".." + head
	subjects, err := r.git(ctx, "log", "--format=%s", waiting, "--")
	if err != nil {
		return err
	}
	ours, others := 0, 0
	for _, s := range strings.Split(strings.TrimSuffix(subjects, "\n"), "\n") {
		if strings.HasPrefix(s, defaults.BackupCommitPrefix) {
			ours++
		} else {
			others++
		}
	}
	if ours == 0 {
		return nil // nothing of hl's to send
	}
	// Named like hl's, but with other files in it.
	archives := defaults.AppsDir + "/*/" + defaults.BackupsDir + "/" + defaults.BackupArchives
	mixed, err := r.git(ctx, "rev-list", "--full-history", waiting, "--", ".", ":(exclude,glob)"+archives)
	if err != nil {
		return err
	}
	if others > 0 || mixed != "" {
		return fmt.Errorf("%s lacks commits that hl didn't make, and hl doesn't push those; check them (`git log %s..`) and run `git push`", r.upstream, r.upstream)
	}

	urls, err := r.git(ctx, "remote", "get-url", "--push", "--all", r.remote)
	if err != nil {
		return err
	}
	to := strings.Split(strings.TrimSpace(urls), "\n")
	for i, u := range to {
		to[i] = withoutLogin(u)
	}
	say("%spushing the backups to %s (%s)%s", dim, r.upstream, strings.Join(to, ", "), reset)
	if _, err := r.git(ctx, "push", "--no-follow-tags", "--recurse-submodules=no", r.remote, head+":"+r.ref); err != nil {
		return fmt.Errorf("%w\nif %s has commits this repository lacks, run `git pull --rebase` and `git push`", err, r.upstream)
	}
	say("%spushed the backups to %s%s", green, r.upstream, reset)
	return nil
}

// git runs git in the homelab folder; an error has all git said.
func (r *homelabRepo) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = r.env
	var out strings.Builder
	cmd.Stdout = &out
	err := compose.Exec(ctx, cmd)
	var ce *compose.Error
	if errors.As(err, &ce) {
		if said := strings.TrimSpace(ce.Stderr + "\n" + out.String()); said != "" {
			err = fmt.Errorf("%w\n%s", err, said)
		}
	}
	return out.String(), err
}

// gitEnv is hl's environment without the variables that tie git to one repository (local) or
// change how it reads paths. With nobody at the terminal, git and ssh fail instead of asking for
// a password, which would hang; the user's own askpass programs still answer.
func gitEnv(local []string, terminal bool) []string {
	env := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(local, name) || strings.HasPrefix(name, "GIT_") && strings.HasSuffix(name, "_PATHSPECS")
	})
	if terminal {
		return env
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "SSH_ASKPASS_REQUIRE=force")
	if os.Getenv("SSH_ASKPASS") == "" {
		env = append(env, "SSH_ASKPASS=false") // the command that only fails
	}
	return env
}

// withoutLogin is a remote's URL without the user or token in it, to print.
func withoutLogin(remote string) string {
	u, err := url.Parse(remote)
	if err != nil || u.User == nil || u.Scheme == "ssh" {
		return remote
	}
	u.User = nil
	return u.String()
}

// onlyInterrupt is err when it is an interruption, else nil.
func onlyInterrupt(err error) error {
	if errors.Is(err, interrupt.ErrInterrupted) {
		return err
	}
	return nil
}
