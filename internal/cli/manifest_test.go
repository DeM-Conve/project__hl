package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DeM-Conve/project__hl/internal/rotation"
)

// writeArchive writes a tar.gz with these files, in this order (name, content).
func writeArchive(t *testing.T, file string, entries ...string) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i := 0; i+1 < len(entries); i += 2 {
		if err := tw.WriteHeader(&tar.Header{Name: entries[i], Mode: 0o600, Size: int64(len(entries[i+1])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(entries[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func manifest(rows string) string {
	m := "format=1\napp=notes\ncreated=2026-12-04T03:00:00+00:00\ndb=postgres\ntag=\n"
	if rows != "" {
		m += "user_rows=" + rows + "\n"
	}
	return m + "sha256.db.sql=00\n"
}

func TestReadManifest(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		name    string
		write   func(string)
		want    rotation.Manifest
		wantOK  bool
		hasData bool
	}{
		{"empty", func(f string) { writeArchive(t, f, "backup-info.txt", manifest("0"), "db.sql", "x") }, rotation.Manifest{App: "notes", Rows: 0, RowsKnown: true}, true, false},
		{"rows", func(f string) { writeArchive(t, f, "backup-info.txt", manifest("42"), "db.sql", "x") }, rotation.Manifest{App: "notes", Rows: 42, RowsKnown: true}, true, true},
		{"no key", func(f string) { writeArchive(t, f, "backup-info.txt", manifest(""), "db.sql", "x") }, rotation.Manifest{App: "notes"}, true, true},
		{"not a count", func(f string) { writeArchive(t, f, "backup-info.txt", manifest("lots"), "db.sql", "x") }, rotation.Manifest{App: "notes"}, true, true},
		{"manifest second, ./ prefix", func(f string) { writeArchive(t, f, "db.sql", "x", "./backup-info.txt", manifest("7")) }, rotation.Manifest{App: "notes", Rows: 7, RowsKnown: true}, true, true},
		{"no manifest", func(f string) { writeArchive(t, f, "db.sql", "x") }, rotation.Manifest{}, false, true},
		{"manifest in a folder", func(f string) { writeArchive(t, f, "x/backup-info.txt", manifest("0")) }, rotation.Manifest{}, false, true},
		{"not gzip", func(f string) { _ = os.WriteFile(f, []byte("-- a plain SQL dump\n"), 0o600) }, rotation.Manifest{}, false, true},
		{"gzip, not tar", func(f string) {
			var b bytes.Buffer
			gz := gzip.NewWriter(&b)
			_, _ = gz.Write([]byte(strings.Repeat("SELECT 1;\n", 100)))
			_ = gz.Close()
			_ = os.WriteFile(f, b.Bytes(), 0o600)
		}, rotation.Manifest{}, false, true},
		{"cut short", func(f string) {
			writeArchive(t, f, "backup-info.txt", manifest("3"))
			b, _ := os.ReadFile(f)
			_ = os.WriteFile(f, b[:len(b)/3], 0o600)
		}, rotation.Manifest{}, false, true},
	} {
		f := filepath.Join(dir, strings.ReplaceAll(c.name, " ", "_")+".tar.gz")
		c.write(f)
		got, ok := rotation.ReadManifest(f)
		if ok != got.Created.Equal(time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)) {
			t.Errorf("%s: created %v", c.name, got.Created)
		}
		got.Created = time.Time{}
		if got != c.want || ok != c.wantOK || hasData(got) != c.hasData {
			t.Errorf("%s: %+v %v (data %v), want %+v %v (data %v)", c.name, got, ok, hasData(got), c.want, c.wantOK, c.hasData)
		}
	}
	if _, ok := rotation.ReadManifest(filepath.Join(dir, "missing.tar.gz")); ok {
		t.Errorf("a missing file has a manifest")
	}
}

// hl restore <app> latest refuses an empty latest when an older backup has data, and says which.
func TestRestoreRefusesEmptyLatest(t *testing.T) {
	f, lab := backupLab(t)
	dir := filepath.Join(lab, "apps", "notes", "backups")
	const (
		empty  = "notes-20261204-030000.tar.gz"
		safety = "notes-pre-restore-20261203-030000.tar.gz"
		data   = "notes-20261202-030000.tar.gz"
	)
	list := safety + "\t10\t2026-12-04T04:00:00+00:00\tpre-restore\n" + empty + "\t10\t2026-12-04T03:00:00+00:00\t\n" +
		"notes-pre-restore-20261203-030000.tar.gz\t10\t2026-12-03T03:00:00+00:00\tpre-restore\n" +
		data + "\t10\t2026-12-02T03:00:00+00:00\t\n"
	f.on(rule{Match: []string{runBackupArgs + " list"}, Stdout: list})
	f.on(rule{Match: []string{runBackupArgs + " restore"}, Stdout: "notes-pre-restore-20261204-050000.tar.gz\n"})
	writeArchive(t, filepath.Join(dir, empty), "backup-info.txt", manifest("0"))
	writeArchive(t, filepath.Join(dir, safety), "backup-info.txt", manifest("9")) // named only when no other has data
	writeArchive(t, filepath.Join(dir, data), "backup-info.txt", manifest("12"))

	r := f.hl("restore", "notes", "latest", "--yes")
	if r.code != 2 {
		t.Fatalf("want exit 2: %s", r)
	}
	contains(t, "restore", r.errOut, "latest ("+empty+") has no user data; the newest backup with data is "+data+" - restore it by name",
		"hint: hl restore notes "+data)
	if len(f.find(runBackupArgs+" verify")) > 0 || len(f.find(runBackupArgs+" restore")) > 0 || len(f.find("stop web")) > 0 {
		t.Errorf("went on after refusing: %v", f.calls())
	}

	// An archive from before user_rows counts as having data.
	writeArchive(t, filepath.Join(dir, data), "backup-info.txt", manifest(""))
	if r = f.hl("restore", "notes", "latest", "--yes"); r.code != 2 {
		t.Errorf("older archive without user_rows: want exit 2: %s", r)
	}

	// By name it restores.
	f.reset()
	f.must("restore", "notes", empty, "--yes")

	// Only a safety backup has data: retention may have kept just that one.
	writeArchive(t, filepath.Join(dir, data), "backup-info.txt", manifest("0"))
	r = f.hl("restore", "notes", "latest", "--yes")
	if r.code != 2 {
		t.Errorf("only a safety backup has data: want exit 2: %s", r)
	}
	contains(t, "restore", r.errOut, "hint: hl restore notes "+safety)

	// So does one newer than latest: what restoring the empty archive earlier replaced.
	const newer = "notes-pre-restore-20261204-040000.tar.gz"
	f.rules = nil
	backupContainers(f, lab)
	f.on(rule{Match: []string{runBackupArgs + " list"}, Stdout: newer + "\t10\t2026-12-04T04:00:00+00:00\tpre-restore\n" +
		empty + "\t10\t2026-12-04T03:00:00+00:00\t\n" + data + "\t10\t2026-12-02T03:00:00+00:00\t\n"})
	writeArchive(t, filepath.Join(dir, newer), "backup-info.txt", manifest("9"))
	r = f.hl("restore", "notes", "latest", "--yes")
	if r.code != 2 {
		t.Errorf("a newer safety backup has data: want exit 2: %s", r)
	}
	contains(t, "restore", r.errOut, "hint: hl restore notes "+newer)
	f.rules = nil
	backupContainers(f, lab)
	f.on(rule{Match: []string{runBackupArgs + " list"}, Stdout: list})
	if err := os.Remove(filepath.Join(dir, newer)); err != nil {
		t.Fatal(err)
	}

	// No other has data: latest restores, empty or not.
	writeArchive(t, filepath.Join(dir, safety), "backup-info.txt", manifest("0"))
	f.must("restore", "notes", "latest", "--yes")
	// latest has data.
	writeArchive(t, filepath.Join(dir, empty), "backup-info.txt", manifest("1"))
	writeArchive(t, filepath.Join(dir, data), "backup-info.txt", manifest("12"))
	f.must("restore", "notes", "latest", "--yes")
	// latest can't be read on the host (another folder, a permission): hl can't tell, and goes on.
	if err := os.Remove(filepath.Join(dir, empty)); err != nil {
		t.Fatal(err)
	}
	f.reset()
	f.must("restore", "notes", "latest", "--yes")
	if len(f.find(runBackupArgs+" restore "+empty)) != 1 {
		t.Errorf("restore latest: %v", f.calls())
	}
}

// A dump from before the contract has no manifest: it counts as having data, as it does for the
// apps, and is named when no contract archive has any.
func TestRestoreLatestCountsOlderDumps(t *testing.T) {
	const (
		empty  = "notes-20261204-030000.tar.gz"
		safety = "notes-pre-restore-20261203-030000.tar.gz"
		dump   = "daily/notes-20261101.sql.gz"
	)
	line := func(name, tag string) string { return name + "\t10\t2026-12-01T03:00:00+00:00\t" + tag + "\n" }
	for _, c := range []struct {
		name, list, emptyRows, safetyRows string
		code                              int
		names                             string
	}{
		{"only a dump", line(empty, "") + line(dump, ""), "0", "", 2, dump},
		{"the newest dump", line(empty, "") + line(dump, "") + line("notes-20261001-030000.sql.gz", ""), "0", "", 2, dump},
		{"a safety dump", line(empty, "") + line("notes-pre-restore-20261101-030000.sql.gz", "pre-restore"), "0", "", 2, "notes-pre-restore-20261101-030000.sql.gz"},
		{"a dump before a newer safety dump", line(empty, "") + line("notes-pre-restore-20261101-030000.sql.gz", "pre-restore") + line(dump, ""), "0", "", 2, dump},
		{"a contract archive has data", line(empty, "") + line(safety, "pre-restore") + line(dump, ""), "0", "9", 2, safety},
		{"an empty safety backup", line(empty, "") + line(safety, "pre-restore") + line(dump, ""), "0", "0", 2, dump},
		{"latest has data", line(empty, "") + line(dump, ""), "3", "", 0, ""},
		{"latest is a dump", line(dump, ""), "0", "", 0, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, lab := backupLab(t)
			dir := filepath.Join(lab, "apps", "notes", "backups")
			writeArchive(t, filepath.Join(dir, empty), "backup-info.txt", manifest(c.emptyRows))
			writeArchive(t, filepath.Join(dir, safety), "backup-info.txt", manifest(c.safetyRows))
			f.on(rule{Match: []string{runBackupArgs + " list"}, Stdout: c.list})
			f.on(rule{Match: []string{runBackupArgs + " restore"}, Stdout: "notes-pre-restore-20261204-050000.tar.gz\n"})
			r := f.hl("restore", "notes", "latest", "--yes")
			if r.code != c.code {
				t.Fatalf("want exit %d: %s", c.code, r)
			}
			if c.names == "" {
				return
			}
			contains(t, "refusal", r.errOut, "latest ("+empty+") has no user data", "hint: hl restore notes "+c.names)
			if n := len(f.find(runBackupArgs+" restore")) + len(f.find("stop web")); n > 0 {
				t.Errorf("went on after refusing: %v", f.calls())
			}
		})
	}
}
