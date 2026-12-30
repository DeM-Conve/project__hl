package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// touch writes an empty file modified at t.
func touch(t *testing.T, path string, at time.Time) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

// stamp is how an archive's name says it was made that long ago.
func stamp(ago time.Duration) string { return time.Now().Add(-ago).Format("20060102-150405") }

func TestNewestBackup(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 11, 20, 1, 0, 0, 0, time.Local)
	for i, n := range []string{
		"my-app-v2-20261120-020000.tar.gz",          // tagged: counts, by its name, not its file time
		"my-app-20261120-010000.tar.gz",             // older, though its file is newer (a git clone)
		"my-app-pre-restore-20261125-010000.tar.gz", // safety backup: doesn't
		"my-app-20261130-010000.sql.gz",             // an older format: ignored
		"my-app-20261130-010000.tar.gz.partial",     // being written: ignored
		"other-20261130-010000.tar.gz",              // another app's: ignored
		"notes.txt",
	} {
		touch(t, filepath.Join(dir, n), base.Add(time.Duration(i)*24*time.Hour))
	}
	got, ok := newestBackup(dir, "my-app")
	if want := base.Add(time.Hour); !ok || !got.Equal(want) {
		t.Errorf("newestBackup = %v %v, want %v", got, ok, want)
	}
	if _, ok := newestBackup(filepath.Join(dir, "missing"), "my-app"); ok {
		t.Errorf("a missing folder has a backup")
	}
	// Its manifest knows the time zone: 03:00 UTC, whatever the app's and this machine's are.
	writeArchive(t, filepath.Join(dir, "my-app-20261204-083000.tar.gz"), "backup-info.txt", manifest("1"))
	if got, ok = newestBackup(dir, "my-app"); !ok || !got.Equal(time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC)) {
		t.Errorf("newestBackup = %v %v, want the manifest's created", got, ok)
	}
}

func TestBackupAge(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.Local)
	for _, c := range []struct {
		ago   time.Duration
		want  string
		stale bool
	}{
		{20 * time.Second, "just now", false},
		{20 * time.Minute, "20m ago", false},
		{3 * time.Hour, "3h ago", false},
		{23 * time.Hour, "23h ago", false},
		{25 * time.Hour, "25h ago !", true},
		{50 * time.Hour, "2d ago !", true},
	} {
		dir := t.TempDir()
		// The file is new (a git clone): the name's time counts.
		touch(t, filepath.Join(dir, "a-"+now.Add(-c.ago).Format("20060102-150405")+".tar.gz"), now)
		if got, stale := backupAge(dir, "a", now); got != c.want || stale != c.stale {
			t.Errorf("%v: %q %v, want %q %v", c.ago, got, stale, c.want, c.stale)
		}
	}
	if got, stale := backupAge(t.TempDir(), "a", now); got != "none" || !stale {
		t.Errorf("empty: %q %v", got, stale)
	}
}

// hl status has a BACKUP column (from the host folder; no container started) and says when
// every app's backups are on this disk; hl doctor warns about the same.
func TestStatusShowsBackups(t *testing.T) {
	f, lab := backupLab(t,
		ctr("hl-notes", "web", "running", "Up 1 minute", ""),
		ctr("hl-notes", "backup", "running", "Up 1 minute", "")+"\t1",
	)
	r := f.must("status")
	contains(t, "status", r.out, "BACKUP", "backups are only on this disk; optional, to keep them on another disk or a synced folder: hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}'")
	if !lineHas(r.out, "notes", "none") || !lineHas(r.out, "static", " - ") {
		t.Errorf("BACKUP column:\n%s", r.out)
	}
	if runs := f.find("compose --project-name"); len(runs) > 0 {
		t.Errorf("status ran compose: %v", runs)
	}
	r = f.must("doctor")
	contains(t, "doctor", r.out, "app notes has no backups yet", "backups are only on this disk")

	dir := filepath.Join(lab, "apps", "notes", "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "notes-" + stamp(72*time.Hour) + ".tar.gz"
	touch(t, filepath.Join(dir, name), time.Now())
	if r = f.must("status"); !lineHas(r.out, "notes", "3d ago !") {
		t.Errorf("stale backup:\n%s", r.out)
	}
	contains(t, "newest backup's path", r.out, "NEWEST BACKUP", filepath.Join("apps", "notes", "backups", name))
	contains(t, "doctor", f.must("doctor").out, "app notes: newest backup is 3d ago", "hl backup notes")

	// Off this machine: the column follows the new folder, and the warning goes.
	drive := filepath.Join(f.home, "drive")
	if err := os.MkdirAll(filepath.Join(drive, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(drive, "notes", "notes-"+stamp(2*time.Hour)+".tar.gz"), time.Now())
	f.must("set", "env.BACKUP_LOCATION="+drive+"/${HL_APP}")
	r = f.must("status")
	lacks(t, "status", r.out, "only on this disk")
	if !lineHas(r.out, "notes", "2h ago") {
		t.Errorf("BACKUP column after set:\n%s", r.out)
	}
	r = f.must("doctor")
	lacks(t, "doctor", r.out, "only on this disk", "notes: newest backup is")
	// The drive here is a folder on the same disk as data/: a note, not a warning.
	contains(t, "doctor", r.out, "- notes backups are on the same disk as your data - fine only if ~/drive/notes is synced off this machine", "all good")
}

// A relative BACKUP_LOCATION (the app's own .env, as compose's ./backups default) is the app
// folder's.
func TestStatusRelativeBackupLocation(t *testing.T) {
	f, lab := backupLab(t)
	f.must("set", "env.BACKUP_LOCATION=") // the homelab's value would win over .env
	cfgDir := filepath.Join(f.home, "my code", "notes")
	if err := os.WriteFile(filepath.Join(cfgDir, ".env"), []byte("BACKUP_LOCATION=./backups\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cfgDir, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(cfgDir, "backups", "notes-"+stamp(5*time.Hour)+".tar.gz"), time.Now())
	r := f.must("status")
	if !lineHas(r.out, "notes", "5h ago") {
		t.Errorf("relative BACKUP_LOCATION:\n%s", r.out)
	}
	lacks(t, "status", r.out, "only on this disk")
	_ = lab
}

// An app's archives needn't be named after its name in hl.yml (a renamed app): in a folder of its
// own the newest one counts, in a shared folder only those with its name.
func TestStatusRenamedAppBackup(t *testing.T) {
	f, lab := backupLab(t)
	dir := filepath.Join(lab, "apps", "notes", "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(dir, "notes-"+stamp(72*time.Hour)+".tar.gz"), time.Now())
	renamed := "renamed.app-" + stamp(2*time.Hour) + ".tar.gz"
	touch(t, filepath.Join(dir, renamed), time.Now())
	touch(t, filepath.Join(dir, "renamed.app-pre-restore-"+stamp(time.Minute)+".tar.gz"), time.Now())
	r := f.must("status")
	if !lineHas(r.out, "notes", "2h ago") {
		t.Errorf("own folder:\n%s", r.out)
	}
	contains(t, "newest backup", r.out, renamed)

	// A folder that isn't named after the app may hold other apps' archives.
	shared := filepath.Join(f.home, "drive")
	if err := os.MkdirAll(shared, 0o755); err != nil {
		t.Fatal(err)
	}
	touch(t, filepath.Join(shared, "notes-"+stamp(72*time.Hour)+".tar.gz"), time.Now())
	touch(t, filepath.Join(shared, renamed), time.Now().Add(-2*time.Hour))
	f.must("set", "notes", "env.BACKUP_LOCATION="+shared)
	if r = f.must("status"); !lineHas(r.out, "notes", "3d ago !") {
		t.Errorf("shared folder:\n%s", r.out)
	}
}

// lineHas reports whether a line of out starts with app and has want in it.
func lineHas(out, app, want string) bool {
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, app+" ") && strings.Contains(l, want) {
			return true
		}
	}
	return false
}

// A backup folder that can't take archives (a file in its place, a read-only folder; a
// root-owned one, which Docker leaves for a drive that wasn't mounted, needs root to make) shows
// as failing in hl status, fails hl doctor and gets a warning from hl up.
func TestBadBackupFolder(t *testing.T) {
	f, lab := backupLab(t,
		ctr("hl-notes", "web", "running", "Up 1 minute", ""),
		ctr("hl-notes", "backup", "running", "Up 1 minute", "")+"\t1",
	)
	dir := filepath.Join(lab, "apps", "notes", "backups")
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := f.must("status")
	if !lineHas(r.out, "notes", "failing !") {
		t.Errorf("BACKUP column:\n%s", r.out)
	}
	contains(t, "status", r.out, "notes: backup folder "+dir+" is a file, not a folder")
	r = f.hl("doctor")
	if r.code != 1 {
		t.Errorf("doctor: want exit 1: %s", r)
	}
	contains(t, "doctor", r.out, "✗ app notes: backup folder "+dir+" is a file, not a folder", "then: hl up notes")
	contains(t, "up", f.must("up", "notes").errOut, "warning: backup folder "+dir+" is a file, not a folder")

	if os.Getuid() == 0 {
		return // root may write anywhere
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	contains(t, "doctor", f.hl("doctor").out, "✗ app notes: backup folder "+dir+" isn't writable")
}

// A backup service that keeps restarting, or is unhealthy, takes no backups: hl doctor fails it
// and points at its logs.
func TestDoctorBackupService(t *testing.T) {
	for _, c := range []struct{ state, status, want string }{
		{"restarting", "Restarting (1) 3 seconds ago", "restarting"},
		{"running", "Up 1 minute (unhealthy)", "unhealthy"},
	} {
		f, _ := backupLab(t,
			ctr("hl-notes", "web", "running", "Up 1 minute", ""),
			ctr("hl-notes", "backup", c.state, c.status, "")+"\t1",
		)
		r := f.hl("doctor")
		if r.code != 1 {
			t.Errorf("%s: want exit 1: %s", c.want, r)
		}
		contains(t, "doctor", r.out, "✗ app notes: its backup service is "+c.want+", so it takes no backups", "see why: hl logs notes backup")
	}
}
