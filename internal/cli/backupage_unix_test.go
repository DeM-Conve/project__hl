//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/DeM-Conve/project__hl/internal/rotation"
)

// Only regular files are archives: a FIFO would block hl status for ever, a link leads elsewhere.
func TestNewestBackupRegularFilesOnly(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "a-20261101-010000.tar.gz")
	writeArchive(t, real, "backup-info.txt", manifest("1"))
	fifo, link := filepath.Join(dir, "a-20261102-010000.tar.gz"), filepath.Join(dir, "a-20261103-010000.tar.gz")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if name, _, ok := newestArchive(dir, "a"); !ok || name != filepath.Base(real) {
			t.Errorf("newest = %q %v", name, ok)
		}
		for _, f := range []string{fifo, link} {
			if _, ok := rotation.ReadManifest(f); ok {
				t.Errorf("read %s", f)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("blocked on a FIFO")
	}
}
