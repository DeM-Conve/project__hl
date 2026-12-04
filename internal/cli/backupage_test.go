package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewestBackup(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{
		"my-app-20261120-010000.tar.gz",
		"my-app-v2-20261122-010000.tar.gz",          // tagged: counts
		"my-app-pre-restore-20261125-010000.tar.gz", // safety backup: doesn't
		"my-app-20261130-010000.sql.gz",             // an older format: ignored
		"my-app-20261130-010000.tar.gz.partial",     // being written: ignored
		"notes.txt",
	} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, ok := newestBackup(dir)
	if want := time.Date(2026, 11, 22, 1, 0, 0, 0, time.Local); !ok || !got.Equal(want) {
		t.Errorf("newestBackup = %v %v, want %v", got, ok, want)
	}
	if _, ok := newestBackup(filepath.Join(dir, "missing")); ok {
		t.Errorf("a missing folder has a backup")
	}
}

func TestBackupAge(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.Local)
	for _, c := range []struct {
		ago   time.Duration
		want  string
		stale bool
	}{
		{20 * time.Minute, "20m ago", false},
		{3 * time.Hour, "3h ago", false},
		{23 * time.Hour, "23h ago", false},
		{25 * time.Hour, "25h ago !", true},
		{50 * time.Hour, "2d ago !", true},
	} {
		dir := t.TempDir()
		name := "a-" + now.Add(-c.ago).Format("20060102-150405") + ".tar.gz"
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if got, stale := backupAge(dir, now); got != c.want || stale != c.stale {
			t.Errorf("%v: %q %v, want %q %v", c.ago, got, stale, c.want, c.stale)
		}
	}
	if got, stale := backupAge(t.TempDir(), now); got != "none" || !stale {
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
	contains(t, "status", r.out, "BACKUP", "backups are only on this disk: hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}'")
	if !lineHas(r.out, "notes", "none") || !lineHas(r.out, "static", " - ") {
		t.Errorf("BACKUP column:\n%s", r.out)
	}
	if runs := f.find("compose --project-name"); len(runs) > 0 {
		t.Errorf("status ran compose: %v", runs)
	}
	r = f.must("doctor")
	contains(t, "doctor", r.out, "app notes has no backups yet", "backups are only on this disk")

	dir := filepath.Join(lab, "data", "notes", "backups")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(dir, "notes-"+time.Now().Add(-72*time.Hour).Format("20060102-150405")+".tar.gz")
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if r = f.must("status"); !lineHas(r.out, "notes", "3d ago !") {
		t.Errorf("stale backup:\n%s", r.out)
	}
	contains(t, "doctor", f.must("doctor").out, "app notes: newest backup is 3d ago", "hl backup notes")

	// Off this machine: the column follows the new folder, and the warning goes.
	drive := filepath.Join(f.home, "drive")
	if err := os.MkdirAll(filepath.Join(drive, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(drive, "notes", "notes-"+time.Now().Add(-2*time.Hour).Format("20060102-150405")+".tar.gz")
	if err := os.WriteFile(fresh, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f.must("set", "env.BACKUP_LOCATION="+drive+"/${HL_APP}")
	r = f.must("status")
	lacks(t, "status", r.out, "only on this disk")
	if !lineHas(r.out, "notes", "2h ago") {
		t.Errorf("BACKUP column after set:\n%s", r.out)
	}
	lacks(t, "doctor", f.must("doctor").out, "only on this disk", "notes: newest backup is")
}

// A relative BACKUP_LOCATION (the app's own .env, as compose's ./backups default) is the app
// folder's.
func TestStatusRelativeBackupLocation(t *testing.T) {
	f, lab := backupLab(t)
	cfgDir := filepath.Join(f.home, "my code", "notes")
	if err := os.WriteFile(filepath.Join(cfgDir, ".env"), []byte("BACKUP_LOCATION=./backups\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cfgDir, "backups"), 0o755); err != nil {
		t.Fatal(err)
	}
	name := "notes-" + time.Now().Add(-5*time.Hour).Format("20060102-150405") + ".tar.gz"
	if err := os.WriteFile(filepath.Join(cfgDir, "backups", name), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r := f.must("status")
	if !lineHas(r.out, "notes", "5h ago") {
		t.Errorf("relative BACKUP_LOCATION:\n%s", r.out)
	}
	lacks(t, "status", r.out, "only on this disk")
	_ = lab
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
