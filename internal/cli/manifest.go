package cli

// What hl reads from an archive's manifest (backup-info.txt, contract §3) on the host, without
// starting the app's backup service.

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// rows is an archive's user_rows: n, with known false when the manifest has no user_rows (an
// archive from before the key, which counts as having data).
type rows struct {
	n     int
	known bool
}

// hasData reports whether the archive counts as having user data: user_rows above 0, or unknown.
func (r rows) hasData() bool { return !r.known || r.n > 0 }

// manifestScanLimit is how many tar entries archiveRows looks at for the manifest (the apps write
// it first).
const manifestScanLimit = 8

// archiveRows reads user_rows from the manifest of the tar.gz archive at file. ok is false when
// there is no manifest to read: the file can't be opened, isn't a tar.gz (an older format), or
// has no backup-info.txt near the start.
func archiveRows(file string) (r rows, ok bool) {
	f, err := os.Open(file)
	if err != nil {
		return rows{}, false
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return rows{}, false
	}
	tr := tar.NewReader(gz)
	for i := 0; i < manifestScanLimit; i++ {
		h, err := tr.Next()
		if err != nil {
			return rows{}, false
		}
		if path.Clean(h.Name) != defaults.BackupManifest || h.Typeflag != tar.TypeReg {
			continue
		}
		return parseRows(io.LimitReader(tr, 64<<10)), true
	}
	return rows{}, false
}

// parseRows reads user_rows from manifest lines (key=value); a value that isn't a count is unknown.
func parseRows(r io.Reader) rows {
	s := bufio.NewScanner(r)
	for s.Scan() {
		k, v, _ := strings.Cut(strings.TrimSpace(s.Text()), "=")
		if k != defaults.BackupUserRowsKey {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
			return rows{n: n, known: true}
		}
		return rows{}
	}
	return rows{}
}

// errEmptyLatest is latest refused: it has no user data, and an older archive has.
var errEmptyLatest = errors.New("latest has no user data")

// emptyLatest refuses latest (as[at]) when its manifest says user_rows=0 and an older archive
// has data (user_rows above 0, or a manifest without the key). It names the newest of those, a
// safety backup only when no other has data: retention may have kept just that one. dir is the
// app's backup folder on the host; an archive hl can't read there is skipped: it can't tell.
func emptyLatest(dir string, as []archive, at int) (older string, err error) {
	if dir == "" {
		return "", nil
	}
	r, ok := archiveRows(filepath.Join(dir, as[at].name))
	if !ok || r.hasData() {
		return "", nil
	}
	for _, a := range as[at+1:] {
		isSafety := a.tag == defaults.BackupReservedTag
		if isSafety && older != "" {
			continue
		}
		if r, ok := archiveRows(filepath.Join(dir, a.name)); ok && r.hasData() {
			if !isSafety {
				return a.name, errEmptyLatest
			}
			older = a.name
		}
	}
	if older != "" {
		return older, errEmptyLatest
	}
	return "", nil
}
