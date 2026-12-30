package cli

// Backup rotation: hl alone deletes the archives beyond keep_backups. After hl backup and hl
// restore it does so right away; for the backups apps make on their own schedule, `hl up` keeps
// a small container running that does the same (internal/rotation).

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	hl "github.com/DeM-Conve/project__hl"
	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
	"github.com/DeM-Conve/project__hl/internal/gen"
	"github.com/DeM-Conve/project__hl/internal/interrupt"
	"github.com/DeM-Conve/project__hl/internal/rotation"
)

// rotationLocks is the folder of the lock files the container shares with hl.
func rotationLocks(cfg *config.Config) string { return filepath.Join(cfg.RotationDir(), "locks") }

// rotationFolder is the app's backup folder as hl rotates it.
func rotationFolder(cfg *config.Config, name string) rotation.Folder {
	a := cfg.Apps[name]
	dir := backupDir(cfg, name, a)
	return rotation.Folder{App: name, Dir: dir, Slug: archiveSlug(cfg, name, a, dir),
		Keep: cfg.Keep(a), Lock: filepath.Join(rotationLocks(cfg), name)}
}

// rotateBackups deletes an app's old archives after hl made or restored one, never the ones in
// protect. A problem is a warning: the backup or restore itself is done.
func rotateBackups(ctx context.Context, cfg *config.Config, name string, protect ...string) {
	f := rotationFolder(cfg, name)
	if f.Dir == "" || !exists(f.Dir) {
		return
	}
	res, err := f.Rotate(ctx, protect...)
	if len(res.Deleted) > 0 {
		say("%sdeleted older backups (keeping %d): %s%s", dim, f.Keep, strings.Join(res.Deleted, ", "), reset)
	}
	if len(res.Unusable) > 0 {
		warn("%s: %s%s", name, rotation.UnusableNote, strings.Join(res.Unusable, ", "))
	}
	if err != nil && ctx.Err() == nil {
		warn("%s: old backups not deleted: %v", name, err)
	}
}

// holdRotation keeps every rotation off the app's backup folder until release is called.
func holdRotation(ctx context.Context, cfg *config.Config, inv *inventory, name string) (release func(), err error) {
	dirs := []string{rotationLocks(cfg)}
	// A container started by an earlier hl, or with another $XDG_STATE_HOME, has its lock files
	// beside its own compose file.
	if pn := cfg.RotationProject(); inv.owner(cfg, pn) == "" {
		for _, c := range inv.of(pn) {
			dir := filepath.Join(filepath.Dir(c.configFiles), "locks")
			if filepath.IsAbs(dir) && exists(dir) && !slices.ContainsFunc(dirs, func(d string) bool { return sameFolder(d, dir) }) {
				dirs = append(dirs, dir)
			}
		}
	}
	var held []func()
	release = func() {
		for _, unlock := range held {
			unlock()
		}
	}
	for _, d := range dirs {
		unlock, err := fsutil.Lock(ctx, filepath.Join(d, name))
		if err != nil {
			release()
			return nil, fmt.Errorf("%s: locking its backups: %w", name, err)
		}
		held = append(held, unlock)
	}
	return release, nil
}

// rotatedFolders are the folders of this homelab's apps whose backup service has a container (the
// ones that back up on a schedule).
func rotatedFolders(cfg *config.Config, inv *inventory) []rotation.Folder {
	var out []rotation.Folder
	for _, n := range cfg.Names() {
		pn := cfg.ProjectName(n)
		if !inv.hasContract(pn) || inv.owner(cfg, pn) != "" {
			continue
		}
		// A folder that is missing or not the user's has been warned about, and would keep the
		// container from starting for the others.
		if f := rotationFolder(cfg, n); f.Dir != "" && exists(f.Dir) && backupFolderProblem(f.Dir) == "" {
			out = append(out, f)
		}
	}
	return out
}

// syncRotation makes the rotation container match the apps that run now: started, recreated when
// a folder or a number changed, or removed when there is nothing to rotate. Only an interrupt is
// an error; the apps run without it.
func syncRotation(ctx context.Context, cfg *config.Config) error {
	inv, err := containers(ctx)
	if err != nil {
		return nil // Docker's trouble has been reported by the command itself
	}
	folders := rotatedFolders(cfg, inv)
	if len(folders) == 0 {
		err = downRotation(ctx, cfg, inv)
	} else if err = inv.mine(cfg, cfg.RotationProject(), "backup rotation"); err == nil {
		err = config.Locked(ctx, cfg.Dir, func() error {
			p, err := rotationProject(cfg, folders)
			if err != nil {
				return err
			}
			step("backup rotation")
			return p.Run(ctx, "up", "--detach")
		})
	}
	if errors.Is(err, interrupt.ErrInterrupted) {
		return err
	}
	if err != nil {
		warn("backup rotation: %v - until `hl up` starts it, old scheduled backups are deleted only by the next hl backup", err)
	}
	return nil
}

// rotationProject writes the container's compose file and the source of its image.
func rotationProject(cfg *config.Config, folders []rotation.Folder) (*compose.Project, error) {
	if err := ownState(cfg); err != nil {
		return nil, err
	}
	dir := cfg.RotationDir()
	build := filepath.Join(dir, "build")
	hash, err := writeRotationSource(build)
	if err != nil {
		return nil, err
	}
	locks := rotationLocks(cfg)
	if err := os.MkdirAll(locks, defaults.DataDirMode); err != nil {
		return nil, err
	}
	text, err := gen.RotationCompose(gen.Rotation{Project: cfg.RotationProject(), Image: defaults.RotationImage + ":" + hash,
		BuildDir: build, LockDir: locks, UID: os.Getuid(), GID: os.Getgid(), Folders: folders})
	if err != nil {
		return nil, err
	}
	f := filepath.Join(dir, defaults.ProxyComposeFile)
	if err := writeGenerated(f, text); err != nil {
		return nil, err
	}
	return &compose.Project{Name: cfg.RotationProject(), Dir: dir, Files: []string{f}, Stdout: stdout, Stderr: stderr}, nil
}

// writeRotationSource writes what the image is built from to dir and returns a hash of it, the
// image's tag: an hl whose source differs builds its own image, the same one doesn't build again.
func writeRotationSource(dir string) (hash string, err error) {
	all := ""
	write := func(name, text string) error {
		all += name + "\n" + text
		return writeGenerated(filepath.Join(dir, filepath.FromSlash(name)), text)
	}
	if err := write("Dockerfile", gen.RotationDockerfile); err != nil {
		return "", err
	}
	if err := write("go.mod", gen.RotationGoMod); err != nil {
		return "", err
	}
	err = fs.WalkDir(hl.RotationSource, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := hl.RotationSource.ReadFile(path)
		if err != nil {
			return err
		}
		return write(path, string(b))
	})
	return gen.Hash([]byte(all)), err
}

// downRotation removes the rotation container, if this homelab has one.
func downRotation(ctx context.Context, cfg *config.Config, inv *inventory) error {
	pn := cfg.RotationProject()
	if len(inv.of(pn)) == 0 || inv.owner(cfg, pn) != "" {
		return nil
	}
	step("backup rotation")
	if err := downByName(ctx, pn); err != nil {
		return fmt.Errorf("stopping the backup rotation: %w", err)
	}
	return nil
}
