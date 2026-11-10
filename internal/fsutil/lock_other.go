//go:build !unix

package fsutil

// Lock does nothing where hl doesn't run (Windows only prints a message).
func Lock(path string) (unlock func(), err error) { return func() {}, nil }
