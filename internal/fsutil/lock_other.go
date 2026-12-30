//go:build !unix

package fsutil

import "context"

// Lock does nothing where hl doesn't run (Windows only prints a message).
func Lock(context.Context, string) (unlock func(), err error) { return func() {}, nil }

// LockDir does nothing where hl doesn't run.
func LockDir(context.Context, string) (unlock func(), err error) { return func() {}, nil }
