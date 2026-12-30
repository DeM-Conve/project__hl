package cli

// What hl restore reads from archives' manifests (backup-info.txt, contract §3) on the host,
// without starting the app's backup service.

import (
	"errors"
	"path/filepath"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/rotation"
)

// hasData reports whether the archive counts as having user data: user_rows above 0, or unknown.
func hasData(m rotation.Manifest) bool { return !m.RowsKnown || m.Rows > 0 }

// errEmptyLatest is latest refused: it has no user data, and another archive has.
var errEmptyLatest = errors.New("latest has no user data")

// emptyLatest refuses latest (as[at]) when its manifest says user_rows=0 and another archive has
// data (user_rows above 0, or a manifest without the key). It names the newest of those, a safety
// backup only when no other has data: rotation may have kept just that one, and one newer than
// latest is what an earlier restore of the empty archive replaced. A backup from before the contract
// (contract §6, e.g. a .sql.gz dump) has no manifest and counts as having data, as it does for the
// apps; it is named only when no contract archive has data. dir is the app's backup folder on the
// host; a contract archive hl can't read there is skipped: it can't tell.
func emptyLatest(dir string, as []archive, at int) (withData string, err error) {
	if dir == "" {
		return "", nil
	}
	m, ok := rotation.ReadManifest(filepath.Join(dir, as[at].name))
	if !ok || hasData(m) {
		return "", nil
	}
	older, olderSafety := "", ""
	for i, a := range as {
		isSafety := a.tag == defaults.BackupReservedTag
		if !rotation.IsArchive(filepath.Base(a.name), "") {
			if isSafety && olderSafety == "" {
				olderSafety = a.name
			} else if !isSafety && older == "" {
				older = a.name
			}
			continue
		}
		if i == at || isSafety && withData != "" {
			continue
		}
		if m, ok := rotation.ReadManifest(filepath.Join(dir, a.name)); ok && hasData(m) {
			if !isSafety {
				return a.name, errEmptyLatest
			}
			withData = a.name
		}
	}
	for _, name := range []string{withData, older, olderSafety} {
		if name != "" {
			return name, errEmptyLatest
		}
	}
	return "", nil
}
