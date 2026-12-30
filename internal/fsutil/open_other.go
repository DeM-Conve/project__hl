//go:build !unix

package fsutil

import "os"

// OpenRegular opens path for reading when it is a regular file, not a link to one.
func OpenRegular(path string) (*os.File, error) {
	if st, err := os.Lstat(path); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, errNotRegular
	}
	return regular(os.Open(path))
}
