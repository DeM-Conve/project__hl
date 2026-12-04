//go:build !windows

package fsutil

import (
	"os"
	"syscall"
)

// Owner is the uid that owns the file info describes; ok is false where it can't be told.
func Owner(info os.FileInfo) (uid int, ok bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

// SameDevice reports whether a and b are on the same filesystem (the same st_dev); ok is false
// when either can't be read.
func SameDevice(a, b string) (same, ok bool) {
	ia, err := os.Stat(a)
	if err != nil {
		return false, false
	}
	ib, err := os.Stat(b)
	if err != nil {
		return false, false
	}
	sa, oka := ia.Sys().(*syscall.Stat_t)
	sb, okb := ib.Sys().(*syscall.Stat_t)
	if !oka || !okb {
		return false, false
	}
	return sa.Dev == sb.Dev, true
}

// Writable reports whether this process may create files in dir (a read-only mount isn't).
func Writable(dir string) bool { return syscall.Access(dir, 2 /* W_OK */) == nil }
