package cli

// An earlier hl kept its generated files in the homelab: generated/<app>/ or apps/<app>/generated/,
// generated/proxy/ and, before those, .hl/. hl reads only the build records from there, and
// `hl up` removes the files once no container mounts them.

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// oldAppStates are the folders an earlier hl may have generated the app's files in, newest first.
func oldAppStates(cfg *config.Config, name string) []string {
	var dirs []string
	if !cfg.HomeTaken(name) { // else apps/<app> is the app's own folder
		dirs = append(dirs, filepath.Join(cfg.AppHome(name), defaults.StateDir))
	}
	for _, root := range oldRoots(cfg) {
		dirs = append(dirs, filepath.Join(root, name))
	}
	return dirs
}

func oldRoots(cfg *config.Config) []string {
	return []string{filepath.Join(cfg.Dir, defaults.StateDir), filepath.Join(cfg.Dir, defaults.OldStateDir)}
}

// adoptBuilds copies the app's build record from where an earlier hl kept it, once, so that a
// changed build setting still rebuilds its image.
func adoptBuilds(cfg *config.Config, name string) error {
	to := buildStateFile(cfg, name)
	if exists(to) {
		return nil
	}
	for _, d := range oldAppStates(cfg, name) {
		if b, err := os.ReadFile(filepath.Join(d, defaults.BuildStateFile)); err == nil {
			return writeGenerated(to, string(b))
		}
	}
	return nil
}

// tidyOldState removes what an earlier hl generated in the homelab. A container started from
// there still mounts it until it is recreated: then the files stay. Files hl didn't write stay
// too, and it says so.
func tidyOldState(ctx context.Context, cfg *config.Config) {
	roots := oldRoots(cfg)
	removed := false
	var left []string // folders to look at for files that aren't hl's
	for _, n := range cfg.Names() {
		dir := filepath.Join(cfg.AppHome(n), defaults.StateDir)
		if cfg.HomeTaken(n) || !isRealDir(dir) || adoptBuilds(cfg, n) != nil {
			continue
		}
		if removeOldFiles(dir, true) {
			removed = true
			left = append(left, dir)
			_ = os.Remove(cfg.AppHome(n)) // only when nothing else is in it
		}
	}
	if exists(roots[0]) || exists(roots[1]) {
		// Together: .hl may be a link to generated.
		if by, err := mountsFrom(ctx, roots); err != nil || by != "" {
			if by != "" {
				say("%snote:%s %s mounts files in %s that an earlier hl generated; `hl up` (without an app) recreates it and removes them", yellow, reset, by, cfg.Dir)
			}
		} else {
			for _, root := range roots {
				if removeOldRoot(cfg, root) {
					removed = true
					left = append(left, root)
				}
			}
		}
	}
	if !removed {
		return
	}
	say("%snote:%s removed the files an earlier hl generated in %s; they are in %s now, the proxy's in %s", yellow, reset, cfg.Dir, tilde(cfg.StateRoot()), tilde(cfg.ProxyDir()))
	for _, dir := range left {
		if files := filesIn(dir); len(files) > 0 {
			say("%snote:%s kept %s: hl didn't generate %s", yellow, reset, dir, strings.Join(files, ", "))
		}
	}
}

// mountsFrom names a container, running or not, that mounts something in one of the folders.
func mountsFrom(ctx context.Context, dirs []string) (string, error) {
	out, err := docker(ctx, "ps", "--all", "--no-trunc", "--format", "{{.Names}}\t{{.Mounts}}")
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(out, "\n") {
		name, mounts, _ := strings.Cut(l, "\t")
		// Docker has the paths as hl gave them: the homelab's, or through any symlink to it.
		all := mounts
		for _, m := range strings.Split(mounts, ",") {
			if filepath.IsAbs(m) {
				all += "," + resolved(m)
			}
		}
		for _, d := range dirs {
			real := filepath.Join(resolved(filepath.Dir(d)), filepath.Base(d))
			if strings.Contains(all, d+string(filepath.Separator)) || strings.Contains(all, real+string(filepath.Separator)) {
				return name, nil
			}
		}
	}
	return "", nil
}

// removeOldRoot removes hl's files from generated/ or .hl/, and reports whether there were any.
func removeOldRoot(cfg *config.Config, root string) bool {
	if to, err := os.Readlink(root); err == nil && filepath.Base(root) == defaults.OldStateDir && to == defaults.StateDir {
		return os.Remove(root) == nil // the link hl left when it renamed the folder
	}
	if !isRealDir(root) {
		return false
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	removed := false
	for _, e := range entries {
		path := filepath.Join(root, e.Name())
		_, isApp := cfg.Apps[e.Name()]
		switch {
		case e.Name() == defaults.LockFile && e.Type().IsRegular():
			removed = os.Remove(path) == nil || removed
		case !e.IsDir() || isApp && adoptBuilds(cfg, e.Name()) != nil:
		case e.Name() == defaults.OldRotationStateDir:
			removed = removeOldRotation(path) || removed
		default:
			removed = removeOldFiles(path, isApp) || removed
		}
	}
	_ = os.Remove(root) // only when it is empty now
	return removed
}

// removeOldRotation removes the files of the backup rotation container an earlier hl ran, and
// reports whether there were any.
func removeOldRotation(dir string) bool {
	if !isRealDir(dir) {
		return false
	}
	removed := false
	for _, d := range []string{"build", "locks"} {
		if d = filepath.Join(dir, d); isRealDir(d) {
			removed = os.RemoveAll(d) == nil || removed
		}
	}
	return removeOldFiles(dir, false) || removed
}

// removeOldFiles removes the files hl generated in dir, then dir if nothing else is in it, and
// reports whether there were any. A build record has nothing in it that says it is hl's: it counts
// beside a file that is, or in an app's folder when it reads like one.
func removeOldFiles(dir string, isApp bool) bool {
	if !isRealDir(dir) {
		return false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	removed := false
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if e.Type().IsRegular() && generatedFile(path) {
			removed = os.Remove(path) == nil || removed
		}
	}
	if builds := filepath.Join(dir, defaults.BuildStateFile); removed || isApp && buildRecord(builds) {
		removed = os.Remove(builds) == nil || removed
	}
	empty := os.Remove(dir) == nil
	return removed || empty && isApp
}

// generatedFile reports whether the file has the name and the first line of one hl generates.
func generatedFile(path string) bool {
	names := []string{defaults.OverrideFile, defaults.EnvFilesOverride, defaults.ProxyComposeFile, defaults.TraefikStaticFile}
	if !slices.Contains(names, filepath.Base(path)) {
		return false
	}
	b, err := os.ReadFile(path)
	first, _, _ := bytes.Cut(b, []byte("\n"))
	return err == nil && bytes.Contains(first, []byte(defaults.GeneratedMark))
}

// buildRecord reports whether the file reads like what recordBuilds writes: a hash per service.
func buildRecord(path string) bool {
	b, err := os.ReadFile(path)
	var record map[string]string
	return err == nil && json.Unmarshal(b, &record) == nil
}

// filesIn are the files in dir and its folders, as paths from dir; at most a few.
func filesIn(dir string) []string {
	const most = 5
	var files []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if len(files) == most {
			files = append(files, "...")
			return fs.SkipAll
		}
		files = append(files, relTo(dir, path))
		return nil
	})
	return files
}

// isRealDir reports whether path is a folder itself, not a link to one.
func isRealDir(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir()
}
