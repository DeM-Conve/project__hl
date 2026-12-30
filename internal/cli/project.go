package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
	"github.com/DeM-Conve/project__hl/internal/gen"
)

// project is the app's own compose project, before hl's override: its
// files, its .env, then the homelab's settings.
func project(cfg *config.Config, name string, a *config.App) (*compose.Project, error) {
	dir := cfg.AppDir(a)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, withHint(fmt.Errorf("%s: app folder %s not found", name, dir),
			"point it at the folder: `hl set %s path=<folder>`, or `hl remove %s` if the app is gone", name, name)
	}
	var files []string
	if len(a.Compose) == 0 {
		f, err := compose.FindFile(dir)
		if err != nil {
			return nil, withHint(fmt.Errorf("%s: %w", name, err),
				"add a compose file to the folder, or name yours: `hl set %s compose=<file>[,<file>...]`", name)
		}
		files = []string{f}
	} else {
		for _, f := range a.Compose {
			f = filepath.Join(dir, f)
			if _, err := os.Stat(f); err != nil {
				return nil, withHint(fmt.Errorf("%s: compose file %s not found", name, f),
					"fix the list: `hl set %s compose=<file>[,<file>...]` (relative to the app's folder), or `hl set %s compose=` for the default", name, name)
			}
			files = append(files, f)
		}
	}
	// Passing --env-file stops compose reading the app's .env by itself, so it goes first.
	var envFiles []string
	envFile := cfg.EnvFile(name, a)
	if exists(envFile) {
		envFiles = append(envFiles, envFile)
	}
	p := &compose.Project{
		Name:     cfg.ProjectName(name),
		Dir:      dir,
		Files:    files,
		EnvFiles: envFiles,
		Env:      cfg.AppEnv(name, a),
		Stdout:   stdout,
		Stderr:   stderr,
	}
	if len(envFiles) > 0 && envFile == cfg.HomeEnvFile(name) {
		// git clone makes it readable by everyone.
		if st, err := os.Stat(envFile); err == nil && st.Mode().Perm()&0o077 != 0 {
			_ = os.Chmod(envFile, defaults.SecretMode)
		}
		if err := useEnvFile(cfg, name, p, envFile); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return p, nil
}

// useEnvFile makes services that load the app's own .env into their containers (`env_file: .env`)
// load the homelab's instead, with a generated compose file. The app's may not even be there.
func useEnvFile(cfg *config.Config, name string, p *compose.Project, envFile string) error {
	f := filepath.Join(cfg.StateDir(name), defaults.EnvFilesOverride)
	if !mentionsEnvFile(p.Files) {
		_ = os.Remove(f) // the app no longer needs it
		return nil
	}
	services, err := p.ServiceEnvFiles(config.LockContext)
	if err != nil {
		var ce *compose.Error
		if errors.As(err, &ce) && strings.Contains(ce.Stderr, "unknown flag") {
			err = withHint(err, "hl needs a newer docker compose to give `env_file: .env` services the homelab's .env: update the compose plugin")
		}
		return err
	}
	content := gen.EnvFiles(services, filepath.Join(p.Dir, defaults.AppEnvFile), envFile)
	if content == "" {
		_ = os.Remove(f)
		return nil
	}
	if err := ownState(cfg); err != nil {
		return err
	}
	if err := writeGenerated(f, content); err != nil {
		return err
	}
	p.Files = append(p.Files, f)
	return nil
}

// mentionsEnvFile reports whether the compose files may give a service an env_file, themselves or
// through another file, so that hl asks compose only then.
func mentionsEnvFile(files []string) bool {
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return true
		}
		for _, w := range []string{"env_file", "include", "extends"} {
			if bytes.Contains(b, []byte(w)) {
				return true
			}
		}
	}
	return false
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// prepared is the app's project with hl's override written and layered on,
// and the data folders its volumes use created.
func prepared(ctx context.Context, cfg *config.Config, name string) (*compose.Project, error) {
	pa, err := prepare(ctx, cfg, name)
	if err != nil {
		return nil, err
	}
	return pa.Project, nil
}

// preparedApp is a prepared project with what hl read to prepare it.
type preparedApp struct {
	*compose.Project
	Model *compose.Model
	// Service is the one behind the proxy, "" with routing none.
	Service string
}

// prepare is prepared, keeping the model and the routed service.
func prepare(ctx context.Context, cfg *config.Config, name string) (*preparedApp, error) {
	a, err := cfg.App(name)
	if err != nil {
		return nil, err
	}
	if !cfg.OldLayout(name) {
		// Before anything is in apps/<app>, so git never sees live data there.
		if err := ignoreApps(ctx, cfg); err != nil {
			return nil, err
		}
	}
	p, err := project(cfg, name, a)
	if err != nil {
		return nil, err
	}
	m, err := p.Model(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	g := gen.App{
		Name:    name,
		Routing: cfg.Routing(a),
		Prefix:  cfg.Prefix(name, a),
		Host:    cfg.Host(name, a),
		Service: a.Service,
		Port:    a.Port,
		Network: cfg.Proxy.Network,
		DataDir: cfg.DataDir(name),
	}
	if g.Routing != config.RoutingNone {
		if g.Service == "" {
			if g.Service, err = m.Exposed(); err != nil {
				return nil, withHint(fmt.Errorf("%s: %w", name, err), "pick it: `hl set %s service=<service>`", name)
			}
		}
		if g.Port == 0 {
			if g.Port, err = m.TargetPort(g.Service); err != nil {
				return nil, withHint(fmt.Errorf("%s: %w", name, err), "say which: `hl set %s port=<port inside the container>`", name)
			}
		}
	}
	if g.Routing != config.RoutingNone {
		if err := gen.Routable(m, g.Service); err != nil {
			return nil, withHint(fmt.Errorf("%s: %w", name, err),
				"run it without the proxy, on its own ports: hl set %s routing=none", name)
		}
	}
	override, dirs, err := gen.Override(g, m)
	if err != nil {
		return nil, withHint(err, "pick one of the app's services: `hl set %s service=<service>` (`hl status %s --compose` lists them)", name, name)
	}
	if err := ownState(cfg); err != nil {
		return nil, err
	}
	if !cfg.OldLayout(name) && cfg.Version < defaults.ConfigVersion {
		// Before anything is in apps/<app>: see defaults.ConfigVersion.
		if err := upgradeConfig(cfg.Dir); err != nil {
			return nil, err
		}
	}
	if err := adoptBuilds(cfg, name); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	dirs = append(dirs, envDataDirs(p.Env, cfg.DataDir(name))...)
	for _, d := range append(dirs, cfg.StateDir(name)) {
		if err := os.MkdirAll(d, defaults.DataDirMode); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	// An app without the contract gets a folder only when its own env asks for one: a shared
	// BACKUP_LOCATION is every app's, and an app that doesn't back up shouldn't get a folder
	// (or a warning about one).
	if _, err := contract(name, m); !errors.Is(err, errNoContract) || ownsEnv(a, defaults.BackupLocationVar) {
		ensureBackupDir(cfg, name, p.Env)
	}
	f := cfg.OverrideFile(name)
	if err := writeGenerated(f, override); err != nil {
		return nil, err
	}
	p.Files = append(p.Files, f)
	routed := ""
	if g.Routing != config.RoutingNone {
		routed = g.Service
	}
	return &preparedApp{Project: p, Model: m, Service: routed}, nil
}

// ownState makes the homelab's folder for generated files.
func ownState(cfg *config.Config) error {
	return withHint(config.EnsureState(cfg.Dir), "hl keeps its files in $XDG_STATE_HOME/%s, by default ~/.local/state/%[1]s: make that a folder you can write", defaults.UserStateDir)
}

// removeState removes what hl generated for an app.
func removeState(cfg *config.Config, name string) {
	_ = os.RemoveAll(cfg.StateDir(name))
	for _, d := range oldAppStates(cfg, name) {
		removeOldFiles(d, true)
	}
	if !cfg.HomeTaken(name) {
		_ = os.Remove(cfg.AppHome(name)) // only when nothing is in it
	}
}

// byName is a compose project known only by its name, for what needs no compose file (down,
// logs) when hl can't prepare it. done removes its empty folder.
func byName(project string) (p *compose.Project, done func(), err error) {
	dir, err := os.MkdirTemp("", "hl-byname-")
	if err != nil {
		return nil, nil, err
	}
	p = &compose.Project{Name: project, Dir: dir, Stdout: stdout, Stderr: stderr}
	return p, func() { _ = os.RemoveAll(dir) }, nil
}

// envDataDirs are the folders inside the app's data folder that its env points at (say
// DATA_LOCATION=${HL_DATA}). hl creates them as the user, as it does for volumes; left to
// Docker, a missing bind-mount source is created owned by root, and an app that runs as the
// user can't write to it. BACKUP_LOCATION is left to ensureBackupDir.
func envDataDirs(env []string, dataDir string) []string {
	var dirs []string
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "HL_") || k == defaults.BackupLocationVar || !filepath.IsAbs(v) {
			continue
		}
		v = filepath.Clean(v)
		if v == dataDir || strings.HasPrefix(v, dataDir+string(filepath.Separator)) {
			dirs = append(dirs, v)
		}
	}
	return dirs
}

// ownsEnv reports whether the app's own env in hl.yml sets key.
func ownsEnv(a *config.App, key string) bool {
	_, own := a.Env[key]
	return own
}

// ensureBackupDir creates the app's BACKUP_LOCATION folder as the user, wherever it points (for
// an app with the backup contract, or one whose env sets it). Inside the homelab's folders
// for data and backups it creates the whole path; anywhere else only the last folder, and only when the one above it
// exists: a drive that isn't mounted gets a warning, not a folder on this machine's disk. A
// relative value is the app's own (compose resolves it), and is left alone.
func ensureBackupDir(cfg *config.Config, name string, env []string) {
	dir := envValue(env, defaults.BackupLocationVar)
	if dir == "" || !filepath.IsAbs(dir) {
		return
	}
	dir = filepath.Clean(dir)
	if p := backupFolderProblem(dir); p != "" {
		warn("%s", p)
		return
	}
	var err error
	if cfg.Holds(dir) {
		err = os.MkdirAll(dir, defaults.DataDirMode)
	} else if exists(dir) {
		return
	} else {
		err = os.Mkdir(dir, defaults.DataDirMode)
		if errors.Is(err, fs.ErrExist) {
			err = nil
		}
	}
	if err != nil {
		warn("backup folder %s can't be created (drive not mounted?); backups for %s will fail", dir, name)
	}
}

// backupFolderProblem says what is wrong with an existing backup folder: it must be a folder
// this user owns and may write to. "" when it is fine or doesn't exist (yet). A folder owned by
// root is what Docker leaves when it mounted a missing path: the drive wasn't mounted, and the
// archives went to this machine's disk, or nowhere.
func backupFolderProblem(dir string) string {
	st, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return ""
	case err != nil:
		return fmt.Sprintf("backup folder %s can't be read: %v", dir, err)
	case !st.IsDir():
		return fmt.Sprintf("backup folder %s is a file, not a folder", dir)
	}
	if uid, ok := fsutil.Owner(st); ok && uid != os.Getuid() {
		if uid == 0 {
			return fmt.Sprintf("backup folder %s is owned by root - Docker made it while the drive was missing; remove it and mount the drive", dir)
		}
		return fmt.Sprintf("backup folder %s is owned by uid %d, not by you (uid %d) - give it to yourself: sudo chown %d %s", dir, uid, os.Getuid(), os.Getuid(), dir)
	}
	if !fsutil.Writable(dir) {
		return fmt.Sprintf("backup folder %s isn't writable (a read-only drive?)", dir)
	}
	return ""
}

// envValue is the value of key in env (KEY=VALUE pairs; the last one wins), "" when unset.
func envValue(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if k, val, ok := strings.Cut(kv, "="); ok && k == key {
			v = val
		}
	}
	return v
}

// writeGenerated writes a generated file atomically, and only when it changed.
func writeGenerated(path, content string) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, []byte(content)) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), defaults.DataDirMode); err != nil {
		return err
	}
	return fsutil.WriteFile(path, []byte(content), defaults.FileMode)
}

// proxy is the Traefik project, its files regenerated from hl.yml
// (proxyProject); it refuses a proxy or network another homelab runs.
func proxy(cfg *config.Config) (*compose.Project, error) {
	p, err := proxyProject(cfg)
	if err != nil {
		return nil, err
	}
	p.Stdout, p.Stderr = stdout, stderr
	return p, nil
}

// ensureProxy starts the proxy first, so apps can join its network.
func ensureProxy(ctx context.Context, cfg *config.Config, inv *inventory) error {
	p, err := proxy(cfg)
	if err != nil {
		return err
	}
	if inv.running(p.Name) {
		return nil
	}
	return config.Locked(ctx, cfg.Dir, func() error {
		// Another hl may have started it while this one waited for the lock.
		if fresh, err := containers(ctx); err == nil && fresh.running(p.Name) {
			return nil
		}
		return startProxy(ctx, cfg, p)
	})
}

// startProxy checks the port and the network, then starts the proxy; args go to compose up.
func startProxy(ctx context.Context, cfg *config.Config, p *compose.Project, args ...string) error {
	if err := checkPort(ctx, cfg); err != nil {
		return err
	}
	if err := replaceStaleNetwork(ctx, cfg); err != nil {
		return err
	}
	if err := checkNetwork(ctx, cfg); err != nil {
		return err
	}
	step("proxy")
	if err := p.Run(ctx, append([]string{"up", "--detach"}, args...)...); err != nil {
		return fmt.Errorf("starting the proxy: %w", err)
	}
	return nil
}

// downByName stops a project hl can't prepare any more (its folder or compose
// file is gone), from what Docker knows about it.
func downByName(ctx context.Context, project string) error {
	p, done, err := byName(project)
	if err != nil {
		return err
	}
	defer done()
	return p.Run(ctx, "down")
}
