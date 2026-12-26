//go:build unix

package config

import (
	"context"
	"errors"
	"testing"
)

// An edit waiting for the lock ends when LockContext does (Ctrl-C).
func TestLockedEditStopsWaiting(t *testing.T) {
	dir := t.TempDir()
	err := Locked(context.Background(), dir, func() error {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		old := LockContext
		LockContext = ctx
		defer func() { LockContext = old }()
		return locked(dir, func() error { return nil })
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
