package fsutil

import "os"

// Owner can't be told on Windows (hl only prints "not supported" there).
func Owner(os.FileInfo) (uid int, ok bool) { return 0, false }

// SameDevice can't be told on Windows.
func SameDevice(a, b string) (same, ok bool) { return false, false }

// Writable is always true on Windows.
func Writable(string) bool { return true }
