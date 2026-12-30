package config

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

// MigrateState renames a homelab's defaults.OldStateDir to defaults.StateDir and leaves a
// relative symlink under the old name: a running proxy's container mounts its config by the old
// path, and has to find it after a restart until hl recreates it. A folder without an hl.yml,
// or without the old folder, is left alone. It reports whether it moved anything.
func MigrateState(ctx context.Context, dir string) (moved bool, err error) {
	old, state := filepath.Join(dir, defaults.OldStateDir), filepath.Join(dir, defaults.StateDir)
	if !isDir(old) {
		return false, nil
	}
	// A generated/ folder with someone's files is theirs: nothing moves into it. Commands that
	// would write there refuse (ForeignState); the others go on.
	if ForeignState(dir) != nil {
		return false, nil
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err != nil {
		return false, nil
	}
	// One new hl at a time: a lock on the homelab folder, which the move doesn't touch.
	unlockDir, err := fsutil.LockDir(ctx, dir)
	if err != nil {
		return false, fmt.Errorf("locking the homelab: %w", err)
	}
	defer unlockDir()
	if !isDir(old) {
		return false, nil // another hl moved it while this one waited
	}
	// An older hl still running holds the lock file in the old folder. It moves with the
	// folder, so whoever locks it under the new name waits for this one too.
	unlock, err := fsutil.Lock(ctx, filepath.Join(old, defaults.LockFile))
	if err != nil {
		return false, fmt.Errorf("locking the homelab: %w", err)
	}
	defer unlock()
	if err := moveState(old, state); err != nil {
		return false, fmt.Errorf("renaming %s to %s: %w", old, state, err)
	}
	if err := os.Symlink(defaults.StateDir, old); err != nil {
		return true, fmt.Errorf("renamed %s to %s, but couldn't link the old name to it (%w) - run `hl up` now", old, state, err)
	}
	ignoreState(filepath.Join(dir, ".gitignore"))
	return true, nil
}

// ForeignState is an error when the homelab's generated folder holds something hl didn't
// write: hl neither writes into nor removes from such a folder.
func ForeignState(dir string) error {
	state := filepath.Join(dir, defaults.StateDir)
	entries, err := os.ReadDir(state)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		if st, serr := os.Stat(state); serr != nil || st.IsDir() {
			return nil // unreadable: writing there says why
		}
	case onlyGenerated(state, entries):
		return nil
	}
	return fmt.Errorf("%s holds files hl didn't generate - hl needs that folder for its own: move it away", state)
}

// isDir reports whether path is a folder itself, not a link to one.
func isDir(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.IsDir()
}

// moveState renames old to state. A state folder that is there already must hold only hl's
// files (an older hl made old again after a move); what it lacks comes over from old.
func moveState(old, state string) error {
	entries, err := os.ReadDir(state)
	if errors.Is(err, fs.ErrNotExist) {
		return os.Rename(old, state)
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		if err := os.Remove(state); err != nil {
			return err
		}
		return os.Rename(old, state)
	}
	err = filepath.WalkDir(old, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == old {
			return err
		}
		rel, err := filepath.Rel(old, path)
		if err != nil {
			return err
		}
		to := filepath.Join(state, rel)
		if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.Rename(path, to); err != nil {
			return err
		}
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(old)
}

// onlyGenerated reports whether a state folder with these entries holds nothing but what hl
// writes there: the lock file and a folder per app (and the proxy) with its generated files.
func onlyGenerated(state string, entries []fs.DirEntry) bool {
	ours := []string{defaults.OverrideFile, defaults.BuildStateFile, defaults.ProxyComposeFile, defaults.TraefikStaticFile}
	for _, e := range entries {
		// Dot files are the lock and the system's own; edit/ held an earlier hl's drafts.
		if e.Name() == defaults.LockFile || strings.HasPrefix(e.Name(), ".") || e.Name() == "edit" ||
			e.Name() == defaults.RotationStateDir {
			continue
		}
		files, err := os.ReadDir(filepath.Join(state, e.Name()))
		if err != nil {
			return false
		}
		for _, f := range files {
			// A leading dot is a file fsutil.WriteFile was interrupted on.
			if f.IsDir() || !slices.Contains(ours, f.Name()) && !strings.HasPrefix(f.Name(), ".") {
				return false
			}
		}
	}
	return true
}

// ignoreState keeps git ignoring the generated files of a homelab whose .gitignore names the
// old folder. A file that doesn't is left as it is.
func ignoreState(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(string(b), "\n")
	for i, l := range lines {
		switch strings.TrimSpace(l) {
		case defaults.OldStateDir, defaults.OldStateDir + "/", "/" + defaults.OldStateDir, "/" + defaults.OldStateDir + "/":
			// Without a slash the old name also matches the link left there.
			lines[i] = "/" + defaults.StateDir + "/\n/" + defaults.OldStateDir
			_ = fsutil.WriteFile(path, []byte(strings.Join(lines, "\n")), defaults.FileMode)
			return
		}
	}
}

// OldGitignore reports whether the homelab's .gitignore is one an earlier hl wrote, unchanged:
// it ignores all of data/, backup archives included. A file anyone edited is left to them.
func OldGitignore(dir string) bool {
	path := filepath.Join(dir, ".gitignore")
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
		return false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	rest, ok := strings.CutPrefix(string(b), defaults.GitignoreHeader+"\n"+defaults.DataDir+"/\n")
	if !ok {
		return false
	}
	now, old := defaults.StateDir, defaults.OldStateDir
	// What earlier builds wrote after data/, and what ignoreState made of it.
	return slices.Contains([]string{
		old + "/\n",
		now + "/\n",
		now + "/\n" + old + "\n",
		"/" + now + "/\n/" + old + "\n",
	}, rest)
}

// UpdateGitignore replaces a .gitignore that OldGitignore reports with the current one.
func UpdateGitignore(dir string) error {
	if !OldGitignore(dir) {
		return nil
	}
	return fsutil.WriteFile(filepath.Join(dir, ".gitignore"), []byte(defaults.Gitignore), defaults.FileMode)
}
