//go:build unix

package config

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

func writeEmpty(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateState(t *testing.T) {
	ctx := context.Background()

	// Not a homelab: left alone.
	dir := t.TempDir()
	writeEmpty(t, filepath.Join(dir, ".hl", "x"))
	if moved, err := MigrateState(ctx, dir); moved || err != nil {
		t.Fatal(moved, err)
	}

	// Many at once: one moves it, none fails.
	writeEmpty(t, filepath.Join(dir, FileName))
	var wg sync.WaitGroup
	moves := make(chan bool, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			moved, err := MigrateState(ctx, dir)
			if err != nil {
				t.Error(err)
			}
			moves <- moved
		}()
	}
	wg.Wait()
	n := 0
	for i := 0; i < 8; i++ {
		if <-moves {
			n++
		}
	}
	if n != 1 {
		t.Errorf("moved %d times", n)
	}

	// An older hl made the old folder again: merged.
	if err := os.Remove(filepath.Join(dir, ".hl")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "generated", "x")); err != nil {
		t.Fatal(err)
	}
	writeEmpty(t, filepath.Join(dir, ".hl", "a", defaults.OverrideFile))
	if moved, err := MigrateState(ctx, dir); !moved || err != nil {
		t.Fatal(moved, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "generated", "a", defaults.OverrideFile)); err != nil {
		t.Error(err)
	}
}

// An older hl holding the lock under the old name is waited for, and whoever locks under the
// new name waits for it too.
func TestMigrateStateWaitsForOldLock(t *testing.T) {
	dir := t.TempDir()
	writeEmpty(t, filepath.Join(dir, FileName))
	unlock, err := fsutil.Lock(context.Background(), filepath.Join(dir, ".hl", defaults.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if moved, err := MigrateState(ctx, dir); moved || err == nil {
		t.Fatal(moved, err)
	}
}
