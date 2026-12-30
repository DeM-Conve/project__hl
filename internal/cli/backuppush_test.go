package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gitLab is backupLab as a real git repository, pushed once to a local bare one, with real git
// on PATH. git runs git in the homelab; put writes a backup archive of notes (or another file).
func gitLab(t *testing.T) (f *fake, lab, remote string, git func(args ...string) string, put func(name string)) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("needs git")
	}
	f, lab = backupLab(t)
	link := filepath.Join(f.bin, "git")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", lab}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	put = func(name string) {
		t.Helper()
		writeArchive(t, filepath.Join(lab, "apps", "notes", "backups", name), "backup-info.txt", manifest("1"))
	}
	remote = filepath.Join(f.home, "remote.git")
	git("init", "--quiet", "--bare", "--initial-branch=main", remote)
	git("init", "--quiet", "--initial-branch=main")
	git("config", "user.name", "Lab Owner")
	git("config", "user.email", "owner@example.com")
	git("config", "commit.gpgsign", "false")
	git("remote", "add", "origin", remote)
	git("add", "hl.yml")
	git("commit", "--quiet", "--message", "start")
	git("push", "--quiet", "--set-upstream", "origin", "main")
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: newest + "\n"})
	return f, lab, remote, git, put
}

const (
	backup1 = "notes-20261119-030000.tar.gz"
	backup2 = "notes-20261120-030000.tar.gz"
	backup3 = "notes-20261121-030000.tar.gz"
)

func inBackups(name string) string { return "apps/notes/backups/" + name }

func TestBackupPushes(t *testing.T) {
	f, lab, _, git, put := gitLab(t)
	for _, a := range []string{backup1, backup2, backup3, "pgdata-cold-1.tar.gz"} {
		put(a)
	}
	// The user's own work: staged, changed and new files, none of them hl's to commit.
	write := func(name, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(lab, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("staged.txt", "mine")
	git("add", "staged.txt")
	write("new.txt", "mine")
	write("apps/notes/backups/half.tmp", "x")

	r := f.must("backup", "notes")
	contains(t, "backup", r.out, "committed the backups of notes; pushing to origin/main", "pushed the backups to origin/main")
	lacks(t, "backup", r.errOut, "warning")
	want := strings.Join([]string{"A\t" + inBackups(backup1), "A\t" + inBackups(backup2), "A\t" + inBackups(backup3)}, "\n")
	if got := git("show", "--name-status", "--format=", "origin/main"); got != want {
		t.Errorf("committed:\n%s\nwant:\n%s", got, want)
	}
	if got := git("log", "-1", "--format=%an <%ae> %cn|%B"); got != "Lab Owner <owner@example.com> Lab Owner|chore: back up notes" {
		t.Errorf("commit is %q", got)
	}
	if got := git("diff", "--cached", "--name-only"); got != "staged.txt" {
		t.Errorf("staged after the backup: %q", got)
	}

	// The next one adds an archive and rotation deletes the oldest.
	put(newest)
	f.must("backup")
	want = "D\t" + inBackups(backup1) + "\nA\t" + inBackups(newest)
	if got := git("show", "--name-status", "--no-renames", "--format=", "origin/main"); got != want {
		t.Errorf("committed:\n%s\nwant:\n%s", got, want)
	}

	// Nothing new: no empty commit.
	head := git("rev-parse", "HEAD")
	r = f.must("backup", "notes")
	lacks(t, "nothing new", r.out+r.errOut, "committed", "warning")
	if git("rev-parse", "HEAD") != head {
		t.Error("made an empty commit")
	}
}

func TestBackupPushFails(t *testing.T) {
	f, _, remote, git, put := gitLab(t)
	put(backup1)
	if err := os.Rename(remote, remote+".away"); err != nil {
		t.Fatal(err)
	}
	r := f.must("backup", "notes")
	contains(t, "failed push", r.errOut, "warning: the backups are committed but not pushed", "does not appear to be a git repository",
		"the commit is waiting in ~/lab")
	if got := git("rev-list", "--count", "origin/main..HEAD"); got != "1" {
		t.Errorf("%s commits waiting, want 1", got)
	}
	// The next backup sends both.
	if err := os.Rename(remote+".away", remote); err != nil {
		t.Fatal(err)
	}
	put(backup2)
	f.must("backup", "notes")
	if got := git("--git-dir", remote, "rev-list", "--count", "main"); got != "3" {
		t.Errorf("the remote has %s commits, want 3", got)
	}
}

// A commit git refuses is a warning too, and what it left staged doesn't break the next one.
func TestBackupCommitFails(t *testing.T) {
	f, lab, _, git, put := gitLab(t)
	put(backup1)
	put(backup2)
	f.must("backup", "notes")
	hook := filepath.Join(lab, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho refused by the hook >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	remove := func(name string) {
		t.Helper()
		if err := os.Remove(filepath.Join(lab, "apps", "notes", "backups", name)); err != nil {
			t.Fatal(err)
		}
	}
	remove(backup1)
	put(backup3)
	r := f.must("backup", "notes")
	contains(t, "refused commit", r.errOut, "warning: the backups are made but not committed", "refused by the hook")

	// As if git had left them staged; the new one is then rotated away.
	git("add", "--all", "apps/notes/backups")
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	remove(backup3)
	r = f.must("backup", "notes")
	lacks(t, "after it", r.errOut, "warning")
	if got := git("show", "--name-status", "--format=", "origin/main"); got != "D\t"+inBackups(backup1) {
		t.Errorf("committed: %s", got)
	}
	if got := git("status", "--porcelain", "--", "apps/notes/backups"); got != "" {
		t.Errorf("left: %s", got)
	}
}

func TestBackupDoesNotPush(t *testing.T) {
	t.Run("push_backups=false", func(t *testing.T) {
		f, _, _, git, put := gitLab(t)
		put(backup1)
		lacks(t, "set", f.must("set", "push_backups=false").out, "apply it")
		head := git("rev-parse", "HEAD")
		f.must("backup", "notes")
		if git("rev-parse", "HEAD") != head {
			t.Error("committed though it is off")
		}
		if r := f.hl("set", "push_backups=maybe"); r.code != 2 {
			t.Errorf("want a usage error: %s", r)
		}
		f.must("set", "push_backups=") // the default again
		f.must("backup", "notes")
		if git("rev-parse", "origin/main") == head {
			t.Error("not pushed with the default")
		}
	})
	t.Run("no upstream", func(t *testing.T) {
		f, _, _, git, put := gitLab(t)
		put(backup1)
		git("branch", "--unset-upstream")
		head := git("rev-parse", "HEAD")
		r := f.must("backup", "notes")
		lacks(t, "backup", r.errOut, "warning")
		if git("rev-parse", "HEAD") != head {
			t.Error("committed without an upstream")
		}
	})
	t.Run("failed backup", func(t *testing.T) {
		f, _, _, git, put := gitLab(t)
		put(backup1)
		f.rules = nil
		f.on(rule{Match: []string{runBackupArgs + " create"}, Exit: 1})
		backupContainers(f, os.Getenv("HL_HOME"))
		head := git("rev-parse", "HEAD")
		if r := f.hl("backup", "notes"); r.code == 0 {
			t.Fatalf("want a failure: %s", r)
		}
		if git("rev-parse", "HEAD") != head {
			t.Error("committed after a failed backup")
		}
	})
	t.Run("inside a bigger repository", func(t *testing.T) {
		f, lab, _, git, put := gitLab(t)
		put(backup1)
		if err := os.Rename(filepath.Join(lab, ".git"), filepath.Join(f.home, ".git")); err != nil {
			t.Fatal(err)
		}
		head := git("rev-parse", "HEAD")
		f.must("backup", "notes")
		if git("rev-parse", "HEAD") != head {
			t.Error("committed to the repository around the homelab")
		}
	})
}
