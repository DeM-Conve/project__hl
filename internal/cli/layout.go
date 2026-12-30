package cli

// The homelab's folder per app (internal/config/layout.go): hl init moves apps to it from the
// layout before, and copies each app's own .env there once.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

// layoutPlan is what hl init does to the homelab's folders.
type layoutPlan struct {
	ignore  bool        // add the .gitignore rules for apps/
	move    []string    // apps whose data moves to apps/<app>/
	skip    [][2]string // apps that stay in data/<app> for now, and why
	imports []string    // apps whose own .env is copied
	running []string    // the ones in skip that only need stopping
}

func (p layoutPlan) empty() bool { return !p.ignore && len(p.move)+len(p.imports) == 0 }

// planLayout looks at the apps in hl.yml, except those in gone. Nothing changes.
func planLayout(ctx context.Context, cfg *config.Config, gone map[string]bool) layoutPlan {
	p := layoutPlan{ignore: !cfg.AppsTaken() && !config.IgnoresApps(cfg.Dir)}
	inv, err := containers(ctx)
	if err != nil {
		inv = nil
	}
	for _, n := range cfg.Names() {
		if gone[n] || cfg.HomeTaken(n) {
			continue
		}
		if exists(cfg.OldDataDir(n)) {
			if why := staysPut(cfg, inv, n); why != "" {
				// All of the app moves or nothing: its .env isn't copied either.
				p.skip = append(p.skip, [2]string{n, why})
				if inv != nil && len(inv.of(cfg.ProjectName(n))) > 0 {
					p.running = append(p.running, n)
				}
				continue
			}
			p.move = append(p.move, n)
		}
		if cfg.ImportsEnv(n, cfg.Apps[n]) {
			p.imports = append(p.imports, n)
		}
	}
	return p
}

// staysPut says why an app's data can't move to apps/<app> now, "" when it can. inv is nil when
// Docker didn't answer.
func staysPut(cfg *config.Config, inv *inventory, name string) string {
	old := cfg.OldDataDir(name)
	oldBackups, newBackups := filepath.Join(old, defaults.BackupsDir), filepath.Join(cfg.AppHome(name), defaults.BackupsDir)
	switch {
	case !cfg.OldLayout(name):
		return fmt.Sprintf("%s exists too, and hl uses that one: compare them and remove one", relTo(cfg.Dir, cfg.NewDataDir(name)))
	case inv == nil:
		return "Docker doesn't answer, so hl can't tell whether it runs"
	case len(inv.of(cfg.ProjectName(name))) > 0:
		return fmt.Sprintf("it has containers: hl down %s, then hl init again", name)
	case nonEmpty(newBackups) && hasArchives(oldBackups):
		return fmt.Sprintf("%s has files already: move them away, then hl init again", relTo(cfg.Dir, newBackups))
	}
	dirs := []string{old}
	if hasArchives(oldBackups) {
		dirs = append(dirs, oldBackups)
	}
	for _, d := range dirs {
		st, err := os.Lstat(d)
		switch {
		case err != nil:
			return err.Error()
		case !st.IsDir():
			return fmt.Sprintf("%s is a link, not a folder: move it by hand", relTo(cfg.Dir, d))
		case !fsutil.Writable(d):
			// Renaming a folder into another one needs write permission on it; what is in it
			// (a database's folder, say) may be anyone's.
			return fmt.Sprintf("you can't write to %s: sudo chown %d %s (only that folder, not what is in it), then hl init again", relTo(cfg.Dir, d), os.Getuid(), d)
		}
	}
	// A path written out would go on pointing at the old folder.
	path := filepath.Join(filepath.Base(cfg.Dir), defaults.DataDir, name)
	for _, env := range []map[string]string{cfg.Env, cfg.Apps[name].Env} {
		for k, v := range env {
			if strings.Contains(v, path) {
				return fmt.Sprintf("env.%s in %s names its folder: use ${%s} there", k, config.FileName, defaults.DataVar)
			}
		}
	}
	envFile := cfg.EnvFile(name, cfg.Apps[name])
	if b, err := os.ReadFile(envFile); err == nil && bytes.Contains(b, []byte(path)) {
		return fmt.Sprintf("%s names its folder %s: change that first", tilde(envFile), path)
	}
	return ""
}

func nonEmpty(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) > 0
}

// hasArchives reports whether dir has backups, of this or an older format. A folder without any
// may be the app's own (a volume called backups) and stays with its data.
func hasArchives(dir string) bool {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".gz") {
			return true
		}
	}
	return false
}

// print adds the plan's lines to hl init's plan.
func (p layoutPlan) print(cfg *config.Config, w func(label, format string, a ...any)) {
	if p.ignore {
		w("gitignore", "+ rules for apps/: git gets each app's .env and backup archives, not its data")
	}
	for _, n := range p.move {
		w("layout", "move %s/%s to %s (backups to %s)", defaults.DataDir, n,
			relTo(cfg.Dir, cfg.NewDataDir(n)), relTo(cfg.Dir, filepath.Join(cfg.AppHome(n), defaults.BackupsDir)))
	}
	for _, s := range p.skip {
		w("layout", "%s/%s stays: %s", defaults.DataDir, s[0], s[1])
	}
	for _, n := range p.imports {
		w("env file", "copy %s to %s", tilde(filepath.Join(cfg.AppDir(cfg.Apps[n]), defaults.AppEnvFile)), relTo(cfg.Dir, cfg.HomeEnvFile(n)))
	}
}

// apply carries the plan out. Moves are renames, so data is never copied or deleted; one that
// fails leaves the app as it was.
func (p layoutPlan) apply(ctx context.Context, out io.Writer, cfg *config.Config) error {
	// Before anything is in apps/, so git never sees live data there.
	if p.ignore {
		if err := config.IgnoreApps(cfg.Dir); err != nil {
			return err
		}
	}
	if len(p.move) > 0 {
		if err := upgradeConfig(cfg.Dir); err != nil {
			return err
		}
	}
	stayed := map[string]bool{}
	err := config.Locked(ctx, cfg.Dir, func() error {
		for _, n := range p.move {
			// Someone may have started it since the plan.
			inv, err := containers(ctx)
			if err != nil {
				return err
			}
			if why := staysPut(cfg, inv, n); why != "" {
				fmt.Fprintf(out, "%swarning:%s %s/%s stays: %s\n", yellow, reset, defaults.DataDir, n, why)
				stayed[n] = true
				continue
			}
			if err := moveApp(cfg, n); err != nil {
				return withHint(fmt.Errorf("%s stays in %s: %w", n, cfg.OldDataDir(n), err), "fix that, then hl init again")
			}
			fmt.Fprintf(out, "moved %s/%s to %s\n", defaults.DataDir, n, relTo(cfg.Dir, cfg.AppHome(n)))
		}
		if len(p.move) > 0 {
			_ = os.Remove(filepath.Join(cfg.Dir, defaults.DataDir)) // only when it is empty now
		}
		return nil
	})
	if err != nil {
		return err
	}
	return importEnv(ctx, out, cfg, slices.DeleteFunc(p.imports, func(n string) bool { return stayed[n] }))
}

// ignoreApps adds the .gitignore rules for apps/ that are missing, and says so.
func ignoreApps(cfg *config.Config) error {
	if cfg.AppsTaken() || config.IgnoresApps(cfg.Dir) {
		return nil
	}
	if err := config.IgnoreApps(cfg.Dir); err != nil {
		return err
	}
	say("added the rules for apps/ to the homelab's .gitignore")
	return nil
}

// moveApp moves an app's backups, then its data. Until the data has moved the app is in the old
// layout, so hl init can finish an interrupted move.
func moveApp(cfg *config.Config, name string) error {
	home := cfg.AppHome(name)
	if err := os.MkdirAll(home, defaults.DataDirMode); err != nil {
		return err
	}
	from, to := filepath.Join(cfg.OldDataDir(name), defaults.BackupsDir), filepath.Join(home, defaults.BackupsDir)
	moved := hasArchives(from)
	if moved {
		if err := os.Rename(from, to); err != nil {
			return err
		}
	}
	if err := os.Rename(cfg.OldDataDir(name), cfg.NewDataDir(name)); err != nil {
		if moved {
			err = errors.Join(err, os.Rename(to, from))
		}
		return err
	}
	adoptState(cfg, name)
	return nil
}

// adoptState takes over the files hl generated for the app in the old layout.
func adoptState(cfg *config.Config, name string) {
	old, now := cfg.OldStateDir(name), cfg.StateDir(name)
	if old == now || !exists(old) || exists(now) || config.ForeignState(cfg.Dir) != nil {
		return
	}
	if os.MkdirAll(filepath.Dir(now), defaults.DataDirMode) == nil {
		_ = os.Rename(old, now)
	}
}

// importEnv copies the apps' own .env files into the homelab, once each.
func importEnv(ctx context.Context, out io.Writer, cfg *config.Config, apps []string) error {
	copied := false
	for _, n := range apps {
		var did bool
		err := config.Locked(ctx, cfg.Dir, func() (err error) {
			did, err = cfg.ImportEnv(n, cfg.Apps[n])
			return err
		})
		if err != nil {
			return fmt.Errorf("%s: copying its .env: %w", n, err)
		}
		if did {
			copied = true
			fmt.Fprintf(out, "copied %s's .env to %s; hl reads that one from now on\n", n, relTo(cfg.Dir, cfg.HomeEnvFile(n)))
		}
	}
	if copied {
		fmt.Fprintf(out, "%snote:%s git commits these files with the homelab, passwords in them included: keep that repository private\n", yellow, reset)
	}
	return nil
}
