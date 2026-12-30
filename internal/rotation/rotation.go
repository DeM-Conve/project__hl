// Package rotation deletes an app's old backup archives (docs/backup-contract.md, §3 and §7).
// hl uses it after hl backup and hl restore, and the backup rotation container runs it for the
// backups apps make on their own schedule. That container is built from this package's source
// (source.go in the repository's root), so it imports only the standard library, defaults and
// fsutil.
package rotation

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

// Folder is one app's backup folder and how many archives to keep in it.
type Folder struct {
	App string `json:"app"`
	Dir string `json:"dir"`
	// Slug is what the app's archive names start with; "" takes every contract archive, for a
	// folder that is only this app's.
	Slug string `json:"slug,omitempty"`
	Keep int    `json:"keep"`
	// Lock is a file whoever rotates holds, and hl restore for as long as it runs, so the archive
	// picked for a restore isn't deleted before the app's own backup command locks the folder.
	Lock string `json:"lock"`
}

// Result is what a rotation did.
type Result struct {
	Deleted []string
	// Unusable are files named like archives that can't be read to the end (damaged, not
	// readable by this user) or whose manifest isn't this app's: neither counted nor deleted.
	Unusable []string
}

// ErrBusy is a backup or restore of the app running now; rotate later.
var ErrBusy = errors.New("a backup or restore is running")

// archiveName matches a contract archive, <app>-[<tag>-]YYYYmmdd-HHMMSS.tar.gz (contract §3).
var archiveName = regexp.MustCompile(`^.+-(\d{8}-\d{6})\.tar\.gz$`)

// IsArchive reports whether name is a contract archive of the app with this slug, any app's when
// slug is "" (not a .partial one being written).
func IsArchive(name, slug string) bool {
	return (slug == "" || strings.HasPrefix(name, slug+"-")) && archiveName.MatchString(name)
}

// NameTime is when the archive called name was made, by its name: the app's local time, taken as
// this machine's. Archives are ordered by it.
func NameTime(name string) (t time.Time, ok bool) {
	m := archiveName.FindStringSubmatch(name)
	if m == nil {
		return t, false
	}
	t, err := time.ParseInLocation("20060102-150405", m[1], time.Local)
	return t, err == nil
}

// archive is a file named like one of the app's archives.
type archive struct {
	name string
	time string // from its name: a copy or a git checkout changes the file's time
	mod  time.Time
	size int64
	m    Manifest
}

// list is the folder's archives by name, newest first.
func (f Folder) list() ([]archive, error) {
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		return nil, err
	}
	var as []archive
	for _, e := range entries {
		if !e.Type().IsRegular() || !IsArchive(e.Name(), f.Slug) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // deleted meanwhile
		}
		as = append(as, archive{name: e.Name(), time: archiveName.FindStringSubmatch(e.Name())[1], mod: info.ModTime(), size: info.Size()})
	}
	sort.Slice(as, func(i, j int) bool {
		a, b := as[i], as[j]
		switch {
		case a.time != b.time:
			return a.time > b.time
		case !a.mod.Equal(b.mod):
			return a.mod.After(b.mod)
		}
		return a.name > b.name
	})
	return as, nil
}

// Rotate deletes the archives beyond f.Keep: it keeps the one with the most user data, then the
// newest others up to f.Keep, and on top of those, when they aren't among them, the file written
// last and the ones named in protect. It returns ErrBusy when the app's backup command or hl
// restore holds the folder.
func (f Folder) Rotate(ctx context.Context, protect ...string) (Result, error) {
	var res Result
	if f.Keep < defaults.MinKeepBackups {
		return res, fmt.Errorf("keep is %d, the least is %d", f.Keep, defaults.MinKeepBackups)
	}
	// Usually nothing to do: no lock, and no lock file made, for that.
	if as, err := f.list(); err != nil || len(as) <= f.Keep {
		return res, err
	}
	for _, l := range []string{f.Lock, filepath.Join(f.Dir, defaults.BackupLockFile)} {
		unlock, err := lock(ctx, l)
		if err != nil {
			return res, err
		}
		defer unlock()
	}
	named, err := f.list()
	if err != nil {
		return res, err
	}
	var as []archive
	for _, a := range named {
		m, ok := readArchive(filepath.Join(f.Dir, a.name), true)
		if !ok || m.App == "" || !strings.HasPrefix(a.name, m.App+"-") || f.Slug != "" && m.App != f.Slug {
			res.Unusable = append(res.Unusable, a.name)
			continue
		}
		a.m = m
		as = append(as, a)
	}
	keep := kept(as, f.Keep)
	for _, p := range protect {
		keep[filepath.Base(p)] = true // as ./name too
	}
	var failed error
	for _, a := range as {
		if keep[a.name] {
			continue
		}
		if ctx.Err() != nil {
			return res, context.Cause(ctx)
		}
		if err := os.Remove(filepath.Join(f.Dir, a.name)); err != nil {
			failed = err
			continue
		}
		res.Deleted = append(res.Deleted, a.name)
	}
	return res, failed
}

// lock takes the lock at path, or gives up with ErrBusy after defaults.RotationLockWait.
func lock(ctx context.Context, path string) (unlock func(), err error) {
	wait, cancel := context.WithTimeout(ctx, defaults.RotationLockWait)
	defer cancel()
	unlock, err = fsutil.Lock(wait, path)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return nil, ErrBusy
	}
	return unlock, err
}

// kept are the names to keep of as (newest first), n of them plus the file written last.
func kept(as []archive, n int) map[string]bool {
	keep := map[string]bool{}
	if len(as) == 0 {
		return keep
	}
	// The fullest first: archives with a wrong, future date in their name count as the newest,
	// and must not take its place.
	keep[as[fullest(as)].name] = true
	last := as[0]
	for _, a := range as {
		if len(keep) < n {
			keep[a.name] = true
		}
		if a.mod.After(last.mod) {
			last = a
		}
	}
	// The archive just made, should a changed clock or time zone have given it an older name.
	keep[last.name] = true
	return keep
}

// fullest is the index of the archive with the most user_rows; of equals the biggest file (an
// app with one user has 1 row before and after losing the rest of its data), then the newest.
// One without the count has data too, how much is unknown: the biggest of those wins when no
// other has rows, or when its file is bigger than the one with the most.
func fullest(as []archive) int {
	known, unknown := -1, -1
	for i, a := range as {
		switch {
		case !a.m.RowsKnown:
			if unknown < 0 || a.size > as[unknown].size {
				unknown = i
			}
		case known < 0 || a.m.Rows > as[known].m.Rows || a.m.Rows == as[known].m.Rows && a.size > as[known].size:
			known = i
		}
	}
	if known < 0 || unknown >= 0 && (as[known].m.Rows == 0 || as[unknown].size > as[known].size) {
		return unknown
	}
	return known
}

// Watch rotates every folder now and then at each interval, until ctx is done. A folder whose
// archives haven't changed since it was last rotated is only listed. A problem is logged once,
// not at every interval.
func Watch(ctx context.Context, folders []Folder, interval time.Duration, logf func(format string, a ...any)) {
	done, said := map[string]string{}, map[string]string{}
	say := func(app, msg string) {
		if msg != "" && msg != said[app] {
			logf("%s: %s", app, msg)
		}
		said[app] = msg
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		for _, f := range folders {
			as, err := f.list()
			if err == nil && done[f.App] == fmt.Sprint(as) {
				continue
			}
			res, err := f.Rotate(ctx)
			for _, d := range res.Deleted {
				logf("%s: deleted %s (keeping %d)", f.App, d, f.Keep)
			}
			switch {
			case ctx.Err() != nil:
				return
			case err != nil: // ErrBusy too: next time
				say(f.App, err.Error())
				continue
			case len(res.Unusable) > 0:
				say(f.App, UnusableNote+strings.Join(res.Unusable, ", "))
			default:
				say(f.App, "")
			}
			if as, err = f.list(); err == nil {
				done[f.App] = fmt.Sprint(as)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// UnusableNote introduces Result.Unusable in messages.
const UnusableNote = "left alone, damaged or not readable as this app's archives: "

// Manifest is what hl reads from an archive's backup-info.txt (contract §3).
type Manifest struct {
	App string
	// Rows is user_rows; RowsKnown is false without the key (an archive from before it), or with
	// a value that isn't a count.
	Rows      int
	RowsKnown bool
	Created   time.Time // zero when it isn't there
}

// manifestScanLimit is how many tar entries readArchive looks at (the apps write it first).
const manifestScanLimit = 8

// ReadManifest reads the manifest of the tar.gz archive at file. ok is false when there is none
// to read: the file can't be opened, isn't a tar.gz (an older format), or has no backup-info.txt
// near the start.
func ReadManifest(file string) (m Manifest, ok bool) { return readArchive(file, false) }

// readArchive is ReadManifest; with whole it also reads the file to its end, so that ok is false
// for a truncated or damaged one (gzip's own length and checksum), whose manifest may be fine.
func readArchive(file string, whole bool) (m Manifest, ok bool) {
	f, err := fsutil.OpenRegular(file)
	if err != nil {
		return m, false
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return m, false
	}
	tr := tar.NewReader(gz)
	for i := 0; i < manifestScanLimit && !ok; i++ {
		h, err := tr.Next()
		if err != nil {
			return m, false
		}
		if path.Clean(h.Name) == defaults.BackupManifest && h.Typeflag == tar.TypeReg {
			m, ok = parseManifest(io.LimitReader(tr, 64<<10)), true
		}
	}
	if ok && whole {
		_, err = io.Copy(io.Discard, gz)
		ok = err == nil
	}
	return m, ok
}

func parseManifest(r io.Reader) (m Manifest) {
	s := bufio.NewScanner(r)
	for s.Scan() {
		k, v, _ := strings.Cut(strings.TrimSpace(s.Text()), "=")
		v = strings.TrimSpace(v)
		switch k {
		case defaults.BackupAppKey:
			m.App = v
		case defaults.BackupCreatedKey:
			m.Created, _ = time.Parse(time.RFC3339, v)
		case defaults.BackupUserRowsKey:
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				m.Rows, m.RowsKnown = n, true
			}
		}
	}
	return m
}
