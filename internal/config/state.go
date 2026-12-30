package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

// The files hl generates are outside the homelab, which holds only the user's things: a folder
// per homelab in the user's state folder.

// stateBase is $XDG_STATE_HOME/hl, by default ~/.local/state/hl.
func stateBase() string {
	base := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(base) { // the XDG spec: a relative one is ignored
		home, err := os.UserHomeDir()
		if err != nil { // no $HOME, as in some service managers
			if u, uerr := user.Current(); uerr == nil {
				home = u.HomeDir
			}
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, defaults.UserStateDir)
}

// StateRoot is where the files generated for the homelab in dir are: <its name>-<hash of its
// path>, the same through any symlink to it.
func StateRoot(dir string) string {
	dir = realDir(dir)
	sum := sha256.Sum256([]byte(dir))
	return filepath.Join(stateBase(), filepath.Base(dir)+"-"+hex.EncodeToString(sum[:])[:12])
}

func realDir(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return dir
}

// EnsureState makes the homelab's StateRoot, with a note of which homelab it is for.
func EnsureState(dir string) error {
	root := StateRoot(dir)
	if StateOwner(root) == realDir(dir) {
		return nil
	}
	if err := os.MkdirAll(root, defaults.DataDirMode); err != nil {
		return fmt.Errorf("making the folder for the files hl generates: %w", err)
	}
	return fsutil.WriteFile(filepath.Join(root, defaults.StateOwnerFile), []byte(realDir(dir)+"\n"), defaults.FileMode)
}

// StateOwner is the homelab folder that root is the StateRoot of, "" when it isn't one.
func StateOwner(root string) string {
	b, err := os.ReadFile(filepath.Join(root, defaults.StateOwnerFile))
	if err != nil {
		return ""
	}
	if dir := strings.TrimSuffix(string(b), "\n"); filepath.IsAbs(dir) {
		return dir
	}
	return ""
}
