package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

// Where an app's things are: apps/<app>/ with .env, backups/, data/ and generated/. An app from
// before that (OldLayout) has data/<app>/ (backups in it) and generated/<app>/ until hl init
// moves it.

// AppsRoot is the folder with a folder for each app.
func (c *Config) AppsRoot() string { return filepath.Join(c.Dir, defaults.AppsDir) }

// AppHome is the app's folder in the homelab (not the app's own folder, AppDir).
func (c *Config) AppHome(name string) string { return filepath.Join(c.AppsRoot(), name) }

// OldDataDir is where the app's data is in the old layout.
func (c *Config) OldDataDir(name string) string {
	return filepath.Join(c.Dir, defaults.DataDir, name)
}

// NewDataDir is where the app's data is in the current layout.
func (c *Config) NewDataDir(name string) string {
	return filepath.Join(c.AppHome(name), defaults.DataDir)
}

// OldLayout reports whether the app's data is still in data/<app>.
func (c *Config) OldLayout(name string) bool {
	if c.HomeTaken(name) {
		return true
	}
	st, err := os.Stat(c.OldDataDir(name))
	return err == nil && st.IsDir() && !exists(c.NewDataDir(name))
}

// HomeTaken reports whether an app's own folder is where hl would keep the named app's things
// (an app cloned into the homelab's apps/). hl never writes there: that app keeps the old layout
// and its own .env.
func (c *Config) HomeTaken(name string) bool {
	home := c.AppHome(name)
	for _, a := range c.Apps {
		if dir := c.AppDir(a); inside(dir, home) || inside(home, dir) {
			return true
		}
	}
	return false
}

// AppsTaken reports whether apps/ holds apps' own folders or projects: git rules for all of apps/
// would be wrong for them.
func (c *Config) AppsTaken() bool {
	for _, a := range c.Apps {
		if inside(c.AppDir(a), c.AppsRoot()) {
			return true
		}
	}
	for _, p := range c.Projects {
		if inside(c.Abs(p), c.AppsRoot()) {
			return true
		}
	}
	return false
}

// DataDir is where the app's volumes live on this machine.
func (c *Config) DataDir(name string) string {
	if c.OldLayout(name) {
		return c.OldDataDir(name)
	}
	return c.NewDataDir(name)
}

// BackupsDir is where the app's archives go by default.
func (c *Config) BackupsDir(name string) string {
	if c.OldLayout(name) {
		return filepath.Join(c.OldDataDir(name), defaults.BackupsDir)
	}
	return filepath.Join(c.AppHome(name), defaults.BackupsDir)
}

// Holds reports whether dir is in one of the homelab's folders for the apps' data and backups.
func (c *Config) Holds(dir string) bool {
	return inside(dir, c.AppsRoot()) || inside(dir, filepath.Join(c.Dir, defaults.DataDir))
}

// StateDir holds the files hl generates for the app.
func (c *Config) StateDir(name string) string {
	if c.OldLayout(name) {
		return c.OldStateDir(name)
	}
	return filepath.Join(c.AppHome(name), defaults.StateDir)
}

// OldStateDir is StateDir in the old layout.
func (c *Config) OldStateDir(name string) string { return filepath.Join(c.StateRoot(), name) }

// HomeEnvFile is the app's env file in the homelab, there or not.
func (c *Config) HomeEnvFile(name string) string {
	return filepath.Join(c.AppHome(name), defaults.AppEnvFile)
}

// EnvFile is the env file compose reads for the app: the homelab's when it has one, else the
// app's own .env. It need not exist.
func (c *Config) EnvFile(name string, a *App) string {
	if f := c.HomeEnvFile(name); exists(f) && !c.HomeTaken(name) {
		return f
	}
	return filepath.Join(c.AppDir(a), defaults.AppEnvFile)
}

// ImportsEnv reports whether the app has a .env of its own that the homelab has no copy of yet.
func (c *Config) ImportsEnv(name string, a *App) bool {
	return !c.HomeTaken(name) && !exists(c.HomeEnvFile(name)) && exists(filepath.Join(c.AppDir(a), defaults.AppEnvFile))
}

// ImportEnv copies the app's own .env into the homelab, once: a file that is there stays as it
// is. It reports whether it copied one.
func (c *Config) ImportEnv(name string, a *App) (bool, error) {
	if !c.ImportsEnv(name, a) {
		return false, nil
	}
	b, err := os.ReadFile(filepath.Join(c.AppDir(a), defaults.AppEnvFile))
	if err != nil {
		return false, err
	}
	return true, writeSecret(c.HomeEnvFile(name), b)
}

// writeSecret writes a file only its owner can read.
func writeSecret(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), defaults.DataDirMode); err != nil {
		return err
	}
	// Before the content: writing keeps an existing file's permissions.
	if exists(path) {
		if err := os.Chmod(path, defaults.SecretMode); err != nil {
			return err
		}
	}
	return fsutil.WriteFile(path, b, defaults.SecretMode)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// inside reports whether path is dir or in it.
func inside(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// IgnoresApps reports whether the homelab's .gitignore has every rule apps/ needs, or there is no
// .gitignore: one removed on purpose isn't put back.
func (c *Config) IgnoresApps() bool {
	b, err := os.ReadFile(filepath.Join(c.Dir, ".gitignore"))
	if err != nil {
		return errors.Is(err, fs.ErrNotExist) // IgnoreApps reports any other error
	}
	return c.missingIgnores(string(b)) == ""
}

// missingIgnores are the rules for apps/ that gitignore lacks: one set for every app, or, when
// apps' own folders are in apps/ too (AppsTaken), a set for each app whose folder there is hl's.
func (c *Config) missingIgnores(gitignore string) string {
	have := map[string]bool{}
	for _, l := range strings.Split(gitignore, "\n") {
		have[strings.TrimSpace(l)] = true
	}
	hasAll := func(rules string) bool {
		for _, l := range strings.Split(strings.TrimSpace(rules), "\n") {
			if !have[l] {
				return false
			}
		}
		return true
	}
	if hasAll(defaults.GitignoreApps) {
		return ""
	}
	if !c.AppsTaken() {
		return defaults.GitignoreApps
	}
	missing := ""
	for _, n := range c.Names() {
		rules := strings.ReplaceAll(defaults.GitignoreApps, "/"+defaults.AppsDir+"/*/", "/"+defaults.AppsDir+"/"+n+"/")
		if !c.HomeTaken(n) && !hasAll(rules) {
			missing += rules
		}
	}
	return missing
}

// IgnoreApps adds the rules IgnoresApps misses to the homelab's .gitignore, at its end so that
// they win over the ones there.
func (c *Config) IgnoreApps() error {
	if c.IgnoresApps() {
		return nil
	}
	path := filepath.Join(c.Dir, ".gitignore")
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	s := strings.TrimRight(string(b), "\n")
	if s != "" {
		s += "\n"
	}
	if !strings.Contains(s, defaults.StateDir) {
		s += "/" + defaults.StateDir + "/\n"
	}
	return fsutil.WriteFile(path, []byte(s+c.missingIgnores(s)), defaults.FileMode)
}
