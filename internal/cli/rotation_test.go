package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

const rotationUp = "--project-name hl_backup-rotation"

// scheduled is notes running with its backup service, which backs up on a schedule.
func scheduled(lab string) []string {
	override := filepath.Join(config.StateRoot(lab), "apps", "notes", "override.yml")
	return []string{ctr("hl-notes", "web", "running", "Up 1 minute (healthy)", override),
		ctr("hl-notes", "backup", "running", "Up 1 minute", override) + "\t1"}
}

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
	f.must("set", "notes", "keep_backups=2")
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

// While hl restore runs, the rotation container can't delete the archive picked.
func TestRestoreHoldsRotation(t *testing.T) {
	f, lab := backupLab(t)
	unlock, err := fsutil.Lock(context.Background(), filepath.Join(config.StateRoot(lab), "_backup-rotation", "locks", "notes"))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := f.hlCtx(ctx, "restore", "notes", older, "--yes"); r.code == 0 || len(f.find(runBackupArgs+" restore")) > 0 {
		t.Errorf("restored without the rotation's lock: %s", r)
	}
}

// A rotation container an earlier hl started, or an hl with another $XDG_STATE_HOME, has its lock
// files beside its own compose file: a restore holds that lock too.
func TestRestoreHoldsRotationStartedElsewhere(t *testing.T) {
	f, lab := backupLab(t, "")
	f.rules = nil
	dir := filepath.Join(lab, "generated", "_backup-rotation")
	unlock, err := fsutil.Lock(context.Background(), filepath.Join(dir, "locks", "notes"))
	if err != nil {
		t.Fatal(err)
	}
	f.containers(append(scheduled(lab), ctr("hl_backup-rotation", "rotation", "running", "Up", filepath.Join(dir, "compose.yml")))...)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r := f.hlCtx(ctx, "restore", "notes", older, "--yes")
	if ctx.Err() == nil || len(f.find(runBackupArgs+" restore")) > 0 {
		t.Errorf("restored without the container's lock: %s", r)
	}
	unlock()
	f.must("restore", "notes", older, "--yes")
}

// hl up starts the rotation container for the apps that back up on a schedule.
func TestUpStartsRotation(t *testing.T) {
	f, lab := backupLab(t, "")
	f.rules = nil
	f.containers(scheduled(lab)...)
	r := f.must("up")
	if ups := f.find(rotationUp, "up --detach"); len(ups) != 1 {
		t.Fatalf("rotation started %d times: %s", len(ups), r)
	}
	file := f.read(filepath.Join(config.StateRoot(lab), "_backup-rotation", "compose.yml"))
	contains(t, "compose.yml", file, "name: hl_backup-rotation", "network_mode: none", "cap_drop: [ALL]",
		`[{"app":"notes","dir":"/backups/notes","keep":3,"lock":"/locks/notes"}]`,
		"source: '"+filepath.Join(lab, "apps", "notes", "backups")+"'", "create_host_path: false")
	lacks(t, "compose.yml", file, "static", "docker.sock")

	contains(t, "set", f.must("set", "keep_backups=7").out, "apply it: hl up")
	f.must("up", "notes")
	contains(t, "compose.yml", f.read(filepath.Join(config.StateRoot(lab), "_backup-rotation", "compose.yml")), `"keep":7`)
	contains(t, "status", f.must("status", "notes").out, "backups  7 kept")

	// It isn't what the user asked for: a failure is a warning, and the apps run.
	f.rules = nil
	f.on(rule{Match: []string{rotationUp, "up"}, Stderr: "no such host\n", Exit: 1})
	f.containers(scheduled(lab)...)
	contains(t, "failed rotation", f.must("up").errOut, "warning: backup rotation")
	contains(t, "doctor", f.hl("doctor").out, "backup rotation isn't running")
}

// The rotation container goes when nothing is left to rotate, and with a bare hl down.
func TestRotationGoes(t *testing.T) {
	f, lab := backupLab(t, "")
	rot := ctr("hl_backup-rotation", "rotation", "running", "Up", filepath.Join(config.StateRoot(lab), "_backup-rotation", "compose.yml"))
	for _, c := range []struct {
		args       []string
		containers []string
		up, down   int
	}{
		{[]string{"down"}, append(scheduled(lab), rot), 0, 1},
		{[]string{"down", "static"}, append(scheduled(lab), rot), 1, 0},
		{[]string{"down", "static"}, []string{rot}, 0, 1},
		{[]string{"down", "static"}, scheduled(lab), 0, 0},
		{[]string{"up", "static"}, []string{rot}, 0, 1},
		{[]string{"remove", "notes"}, append(scheduled(lab), rot), 0, 1},
	} {
		f.rules = nil
		f.reset()
		f.containers(c.containers...)
		f.must(c.args...)
		if up, down := len(f.find(rotationUp, " up ")), len(f.find(rotationUp, " down")); up != c.up || down != c.down {
			t.Errorf("hl %v: %d up, %d down, want %d and %d", c.args, up, down, c.up, c.down)
		}
	}
	f.rules = nil
	f.containers(rot)
	if r := f.hl("set", "name=other"); r.code == 0 || !strings.Contains(r.errOut, "the backup rotation") {
		t.Errorf("renamed the homelab under a running rotation: %s", r)
	}
}

// The source hl carries is complete: it builds on its own, without a network.
func TestRotationSourceBuilds(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("needs go")
	}
	dir := t.TempDir()
	hash, err := writeRotationSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := writeRotationSource(t.TempDir()); err != nil || again != hash {
		t.Errorf("the hash changes: %s, %s, %v", hash, again, err)
	}
	cmd := exec.Command(gobin, "build", "-o", filepath.Join(t.TempDir(), "rotation"), "./internal/rotation/service")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOFLAGS=", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}
