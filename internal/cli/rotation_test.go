package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func backupFiles(t *testing.T, dir string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		files[i] = filepath.Base(files[i])
	}
	return strings.Join(files, " ")
}

// hl backup and hl restore delete the older archives right away, by hl's number.
func TestBackupRotates(t *testing.T) {
	f, lab := backupLab(t)
	dir := filepath.Join(lab, "apps", "notes", "backups")
	const d1, d2, d3, d4 = "notes-20261119-030000.tar.gz", "notes-20261120-030000.tar.gz", "notes-20261121-030000.tar.gz", "notes-20261122-030000.tar.gz"
	for _, a := range []string{d1, d2, d3, d4, newest} {
		rows := "1"
		if a == d1 {
			rows = "50"
		}
		writeArchive(t, filepath.Join(dir, a), "backup-info.txt", manifest(rows))
	}
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: newest + "\n"})
	r := f.must("backup", "notes")
	contains(t, "backup", r.out, "deleted older backups (keeping 3): "+d3+", "+d2)
	if got, want := backupFiles(t, dir), strings.Join([]string{d1, d4, newest}, " "); got != want {
		t.Errorf("left %s, want %s", got, want)
	}

	// The archive restored and the safety backup stay, whatever the number.
	contains(t, "set", f.must("set", "notes", "keep_backups=2").out, "apply it: hl backup")
	writeArchive(t, filepath.Join(dir, d2), "backup-info.txt", manifest("1"))
	const safety = "notes-pre-restore-20261118-030000.tar.gz" // named by a clock that is behind
	writeArchive(t, filepath.Join(dir, safety), "backup-info.txt", manifest("1"))
	f.on(rule{Match: []string{runBackupArgs + " restore"}, Stdout: safety + "\n"})
	f.must("restore", "notes", "./"+d2, "--yes")
	if got, want := backupFiles(t, dir), strings.Join([]string{d1, d2, newest, safety}, " "); got != want {
		t.Errorf("after the restore: left %s, want %s", got, want)
	}

	// A delete that is refused doesn't fail the backup.
	if os.Getuid() != 0 {
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(dir, 0o755) }()
		r = f.must("backup", "notes")
		contains(t, "refused delete", r.errOut, "warning: notes: old backups not deleted")
	}
}

// hl up and hl down remove the container an earlier hl ran for scheduled backups, with its image
// and folder, but not another homelab's; without one they ask Docker nothing about it.
func TestOldRotationContainerGoes(t *testing.T) {
	const down, rm = "--project-name hl_backup-rotation", "image rm hl-backup-rotation:abc"
	for _, args := range [][]string{{"up"}, {"up", "static"}, {"down"}, {"down", "static"}} {
		f, lab := backupLab(t, "")
		dir := filepath.Join(lab, "generated", "_backup-rotation")
		write(t, filepath.Join(dir, "compose.yml"), mark)
		write(t, filepath.Join(dir, "locks", "notes"), "")
		f.rules = nil
		f.on(rule{Match: []string{"image ls", "reference=hl-backup-rotation"}, Stdout: "hl-backup-rotation:abc\nhl-backup-rotation:def\n"})
		f.containers(ctr("hl_backup-rotation", "rotation", "running", "Up", filepath.Join(dir, "compose.yml")))
		f.must(args...)
		if len(f.find(down, " down")) != 1 || len(f.find(rm)) != 1 || len(f.find("image rm hl-backup-rotation:def")) != 1 || exists(dir) {
			t.Errorf("hl %v left it: %v", args, f.calls())
		}

		f.rules = nil
		f.reset()
		f.containers("")
		f.must(args...)
		if len(f.find(down)) != 0 || len(f.find("image ls")) != 0 {
			t.Errorf("hl %v again: %v", args, f.calls())
		}

		f.rules = nil
		f.reset()
		f.containers(ctr("hl_backup-rotation", "rotation", "running", "Up", "/other/generated/_backup-rotation/compose.yml"))
		f.must(args...)
		if len(f.find(down)) != 0 {
			t.Errorf("hl %v removed another homelab's", args)
		}
	}
}

// hl up of one app leaves the others' schedulers of an earlier hl running: the container that
// deletes their old backups goes only when no scheduler is left.
func TestOldRotationStaysWhileSchedulersRun(t *testing.T) {
	f, lab := backupLab(t, "")
	dir := filepath.Join(lab, "generated", "_backup-rotation")
	override := filepath.Join(lab, "apps", "notes", "generated", "override.yml")
	write(t, filepath.Join(dir, "compose.yml"), mark)
	rot := ctr("hl_backup-rotation", "rotation", "running", "Up", filepath.Join(dir, "compose.yml"))
	backup := ctr("hl-notes", "backup", "running", "Up", override)
	const old = mark + "services:\n  backup:\n    volumes:\n      - type: bind\n"
	const down = "--project-name hl_backup-rotation"
	for _, c := range []struct {
		name, override string
		containers     []string
		stays          bool
	}{
		{"scheduler", old, []string{rot, backup}, true},
		{"already stopped", old, []string{rot}, false},
		{"routed or ordinary service, volume called backup", "services:\n  backup:\n    ports: !reset []\nvolumes:\n  backup:\n    driver: local\n", []string{rot, backup}, false},
	} {
		write(t, filepath.Join(dir, "compose.yml"), mark)
		write(t, override, c.override)
		f.rules = nil
		f.reset()
		f.containers(c.containers...)
		r := f.must("up", "static")
		if gone := len(f.find(down, " down")) == 1 && !exists(dir); gone == c.stays {
			t.Errorf("%s: removed %v: %s", c.name, gone, r)
		}
		if c.stays {
			contains(t, c.name, r.out, "the backup schedule of notes still runs")
			// Also once hl up has removed the override it was started with.
			contains(t, c.name+" again", f.must("up", "static").out, "the backup schedule of notes still runs")
		}
	}

	f.rules = nil
	f.containers(rot)
	if r := f.hl("set", "name=other"); r.code == 0 || !strings.Contains(r.errOut, "the backup rotation") {
		t.Errorf("renamed the homelab under a running rotation: %s", r)
	}
}
