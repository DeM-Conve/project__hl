package cli

// After hl backup, the archives in apps/<app>/backups are committed and pushed when the homelab
// is a git repository whose branch has an upstream (push_backups, on by default). git runs with
// the repository's own config: identity, credentials, hooks, where it pushes.

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/interrupt"
)

// pushBackups commits new and deleted archives, and nothing else, and pushes. The backups are
// made already, so a problem is a warning; only an interrupt is an error.
func pushBackups(ctx context.Context, cfg *config.Config) error {
	if !cfg.PushesBackups() {
		return nil
	}
	// The homelab must be the repository itself: in a bigger one (a home folder, say) hl can't
	// know that archives of people's data belong there.
	prefix, err := homelabGit(ctx, cfg, "rev-parse", "--show-prefix")
	if err != nil || strings.TrimSpace(prefix) != "" {
		return onlyInterrupt(err)
	}
	upstream, err := homelabGit(ctx, cfg, "rev-parse", "--abbrev-ref", "@{upstream}")
	upstream = strings.TrimSpace(upstream)
	if err != nil || upstream == "" {
		return onlyInterrupt(err)
	}

	apps, err := commitBackups(ctx, cfg)
	if errors.Is(err, interrupt.ErrInterrupted) {
		return err
	}
	if err != nil {
		warn("the backups are made but not committed to git: %v", err)
		return nil
	}
	if len(apps) == 0 {
		return nil
	}
	say("%scommitted the backups of %s; pushing to %s%s", dim, strings.Join(apps, ", "), upstream, reset)
	if _, err := homelabGit(ctx, cfg, "push"); err != nil {
		warn("the backups are committed but not pushed: %v\nthe commit is waiting in %s: `git push` there sends it, and so does the next hl backup",
			err, tilde(cfg.Dir))
		return onlyInterrupt(err)
	}
	say("%spushed the backups to %s%s", green, upstream, reset)
	return nil
}

// commitBackups commits the changed archives and returns the apps they are of. What else is
// staged stays staged and out of the commit.
func commitBackups(ctx context.Context, cfg *config.Config) ([]string, error) {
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
	out, err := homelabGit(ctx, cfg, args...)
	if err != nil {
		return nil, err
	}
	var add, commit, apps []string
	for _, e := range strings.Split(out, "\x00") {
		if len(e) < 4 {
			continue
		}
		state, path := e[:2], e[3:]
		if state[1] != ' ' { // else it is staged as it is; git add fails on a staged deletion
			add = append(add, path)
		}
		if state == "AD" {
			continue // staged but never committed, and gone: nothing to commit
		}
		commit = append(commit, path)
		if app := strings.Split(path, "/")[1]; !slices.Contains(apps, app) {
			apps = append(apps, app)
		}
	}
	if len(add) > 0 {
		if _, err := homelabGit(ctx, cfg, append([]string{"--literal-pathspecs", "add", "--all", "--"}, add...)...); err != nil {
			return nil, err
		}
	}
	if len(commit) == 0 {
		return nil, nil
	}
	slices.Sort(apps)
	_, err = homelabGit(ctx, cfg, append([]string{"--literal-pathspecs", "commit", "--quiet", "--only",
		"--message", "chore: back up " + strings.Join(apps, ", "), "--"}, commit...)...)
	return apps, err
}

// homelabGit runs git in the homelab folder; an error has all git said.
func homelabGit(ctx context.Context, cfg *config.Config, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", cfg.Dir}, args...)...)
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

// onlyInterrupt is err when it is an interruption, else nil.
func onlyInterrupt(err error) error {
	if errors.Is(err, interrupt.ErrInterrupted) {
		return err
	}
	return nil
}
