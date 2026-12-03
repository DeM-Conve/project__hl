package cli

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyLab is a homelab whose notes app keeps its backups in a host folder (a bind mount at
// /backups, as BACKUP_LOCATION makes it) and whose hl.yml copies them to copy/; extra goes
// into hl.yml as it is.
func copyLab(t *testing.T, extra string) (f *fake, lab, backups, copyDir string) {
	t.Helper()
	f = newFake(t)
	backups = filepath.Join(f.home, "notes backups")
	model := strings.Replace(notesModel, `"backup":{"labels"`,
		`"backup":{"volumes":[{"type":"bind","source":"`+backups+`","target":"/backups"}],"labels"`, 1)
	notes := f.app("notes", model)
	lab = f.lab("lab", "apps:\n  notes: {path: '"+notes+"'}\n"+extra)
	override := filepath.Join(lab, ".hl", "notes", "override.yml")
	f.containers(ctr("hl-notes", "web", "running", "Up 1 minute (healthy)", override), ctr("hl-notes", "db", "running", "Up 1 minute", override))
	return f, lab, backups, filepath.Join(lab, "copy", "notes")
}

// writeArchive writes a contract archive whose manifest has this payload checksum.
func writeArchive(t *testing.T, dir, name, sum string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	info := "format=1\napp=notes\ncreated=2026-11-23T03:00:00+00:00\nsha256.db.sql=" + sum + "\n"
	// A random restrict key on every dump, as pg_dump writes it: not a change of data.
	key := filepath.Base(file.Name())
	dump := "\\restrict " + key + "\n-- " + sum + "\n\\unrestrict " + key + "\n"
	for n, body := range map[string]string{"backup-info.txt": info, "db.sql": dump} {
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []interface{ Close() error }{tw, gz, file} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// files are the names in dir, sorted.
func files(t *testing.T, dir string) string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var ns []string
	for _, e := range es {
		ns = append(ns, e.Name())
	}
	return strings.Join(ns, " ")
}

func TestBackupCopy(t *testing.T) {
	f, _, backups, copyDir := copyLab(t, "backup_copy_to: copy\nbackup_copy_keep: 2\n")
	const (
		a = "notes-20261121-030000.tar.gz"
		b = "notes-20261122-030000.tar.gz"
		c = "notes-v2-20261123-030000.tar.gz"
		d = "notes-20261124-030000.tar.gz"
	)
	writeArchive(t, backups, a, "aaa")
	// A newer safety backup is never what gets copied.
	writeArchive(t, backups, "notes-pre-restore-20261121-050000.tar.gz", "zzz")
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: a + "\n"})

	r := f.must("backup")
	contains(t, "first copy", r.out, "copied "+a+" to "+copyDir)
	if got := files(t, copyDir); got != a {
		t.Fatalf("copy has %q, want %q", got, a)
	}
	if st, err := os.Stat(filepath.Join(copyDir, a)); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("the copy keeps the archive's permissions: %v %v", st.Mode(), err)
	}

	// Again: the copy has it.
	contains(t, "again", f.must("backup").out, a+" is in the copy already")

	// A newer archive with the same data isn't copied.
	writeArchive(t, backups, b, "aaa")
	contains(t, "same data", f.must("backup").out, "unchanged since "+a)
	if got := files(t, copyDir); got != a {
		t.Fatalf("copy has %q, want %q", got, a)
	}

	// New data is copied; a tagged one too. backup_copy_keep: 2 keeps the newest two.
	writeArchive(t, backups, c, "ccc")
	f.must("backup")
	writeArchive(t, backups, d, "ddd")
	r = f.must("backup")
	contains(t, "keep", r.out, "copied "+d, "removed the old copy "+a)
	if got, want := files(t, copyDir), d+" "+c; got != want {
		t.Errorf("copy has %q, want %q", got, want)
	}

	// A tagged backup (--tag) is a one-off: the copy is left alone.
	f.reset()
	r = f.must("backup", "notes", "--tag", "before-upgrade")
	if strings.Contains(r.out, "copy") {
		t.Errorf("--tag copied: %s", r.out)
	}
}

func TestBackupCopyAfterFailedBackup(t *testing.T) {
	f, _, backups, copyDir := copyLab(t, "backup_copy_to: copy\n")
	const a = "notes-20261121-030000.tar.gz"
	writeArchive(t, backups, a, "aaa")
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stderr: "database unreachable\n", Exit: 1})
	// The backup fails (the app is down, say), and its newest backup is still copied.
	r := f.hl("backup")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "copied anyway", r.out, "copied "+a)
	if got := files(t, copyDir); got != a {
		t.Errorf("copy has %q, want %q", got, a)
	}

	// Nothing to copy at all is a failure with the way out.
	if err := os.Remove(filepath.Join(backups, a)); err != nil {
		t.Fatal(err)
	}
	r = f.hl("backup", "notes")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "nothing to copy", r.errOut, "backup failed")
}

func TestRestoreFromCopy(t *testing.T) {
	f, _, backups, copyDir := copyLab(t, "backup_copy_to: copy\n")
	const (
		a = "notes-20261121-030000.tar.gz"
		b = "notes-20261122-030000.tar.gz"
	)
	writeArchive(t, copyDir, a, "aaa")
	writeArchive(t, copyDir, b, "bbb")
	f.on(rule{Match: []string{runBackupArgs + " restore"}, Stdout: "notes-pre-restore-20261123-040000.tar.gz\n"})

	// latest is the copy's newest; it is put into the app's backup folder, then restored.
	r := f.must("restore", "notes", "latest", "--yes", "--from-copy")
	contains(t, "from copy", r.out, "copied "+b+" from "+copyDir, "verifying "+b, "restored notes from "+b)
	if got := files(t, backups); got != b {
		t.Errorf("app's backups: %q, want %q", got, b)
	}
	if len(f.find(runBackupArgs+" restore "+b)) != 1 || len(f.find(runBackupArgs+" list")) != 0 {
		t.Errorf("restore from the copy: %v", f.calls())
	}

	// By name.
	f.reset()
	f.must("restore", "notes", a, "--yes", "--from-copy")
	if len(f.find(runBackupArgs+" restore "+a)) != 1 {
		t.Errorf("restore by name from the copy: %v", f.calls())
	}

	// A name the copy doesn't have: nothing runs.
	f.reset()
	r = f.hl("restore", "notes", "notes-20200101-000000.tar.gz", "--yes", "--from-copy")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "not in copy", r.errOut, "is not in the backup copy", a, b)
	if runs := f.find("run --rm"); len(runs) > 0 {
		t.Errorf("ran the backup for a missing archive: %v", runs)
	}
}

func TestRestoreFromCopyNotSetUp(t *testing.T) {
	f, _, _, _ := copyLab(t, "")
	r := f.hl("restore", "notes", "latest", "--yes", "--from-copy")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "no copy", r.errOut, "no backup copy is set up", "hl set backup_copy_to=")
	// hl backup without backup_copy_to copies nothing.
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: "notes-20261121-030000.tar.gz\n"})
	if r := f.must("backup"); strings.Contains(r.out, "copy") {
		t.Errorf("copied without backup_copy_to: %s", r.out)
	}
}

func TestBackupCopyKeepInvalid(t *testing.T) {
	f, _, _, _ := copyLab(t, "backup_copy_to: copy\nbackup_copy_keep: -1\n")
	r := f.hl("backup")
	if r.code == 0 {
		t.Fatalf("want a refusal: %s", r)
	}
	contains(t, "keep", r.out+r.errOut, "backup_copy_keep")
}
