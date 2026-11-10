//go:build unix

package fsutil

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// Lock takes an exclusive lock on the file at path (created if needed, with
// its folder), waiting while another process holds it. The lock goes with
// the process, so a crash or Ctrl-C never leaves it held. Call unlock to
// release it.
func Lock(path string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), defaults.DataDirMode); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, defaults.FileMode)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil // closing releases the lock
}
