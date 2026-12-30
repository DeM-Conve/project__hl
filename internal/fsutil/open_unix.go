//go:build unix

package fsutil

import (
	"os"
	"syscall"
)

// OpenRegular opens path for reading when it is a regular file: it neither follows a link there
// nor waits for a FIFO's writer.
func OpenRegular(path string) (*os.File, error) {
	return regular(os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0))
}
