//go:build unix

package fsutil

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// Lock takes an exclusive lock on the file at path (created if needed, with its folder),
// waiting while another process holds it, until ctx is done. The lock goes with the process,
// so a crash or Ctrl-C never leaves it held. Call unlock to release it.
func Lock(ctx context.Context, path string) (unlock func(), err error) {
	if err := os.MkdirAll(filepath.Dir(path), defaults.DataDirMode); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, defaults.FileMode)
	if err != nil {
		return nil, err
	}
	return flock(ctx, f)
}

func flock(ctx context.Context, f *os.File) (unlock func(), err error) {
	for {
		// Without blocking, so that Ctrl-C ends the wait.
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil // closing releases the lock
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, context.Cause(ctx)
		case <-time.After(defaults.LockRetry):
		}
	}
}

// LockDir is Lock on an existing folder itself, so that it creates nothing.
func LockDir(ctx context.Context, path string) (unlock func(), err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return flock(ctx, f)
}
