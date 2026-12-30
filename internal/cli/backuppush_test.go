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
	f.must("set", "push_backups=true")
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
	f, lab, remote, git, put := gitLab(t)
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
	contains(t, "backup", r.out, "committed the backups of notes", "pushing the backups to origin/main ("+remote+")", "pushed the backups to origin/main")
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

	if got := git("diff", "--cached", "--name-only"); got != "" {
		t.Errorf("left staged: %s", got)
	}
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
	t.Run("off by default", func(t *testing.T) {
		f, _, _, git, put := gitLab(t)
		put(backup1)
		for _, v := range []string{"push_backups=", "push_backups=false"} {
			lacks(t, "set", f.must("set", v).out, "apply it")
			head := git("rev-parse", "HEAD")
			r := f.must("backup", "notes")
			lacks(t, v, r.errOut, "push_backups")
			if git("rev-parse", "HEAD") != head {
				t.Errorf("committed with %s", v)
			}
			f.must("set", "push_backups=true")
		}
		contains(t, "set both", f.must("set", "push_backups=true", "keep_backups=3").out, "apply it: hl backup")
		if r := f.hl("set", "push_backups=maybe"); r.code != 2 {
			t.Errorf("want a usage error: %s", r)
		}
	})
	t.Run("no upstream", func(t *testing.T) {
		f, _, _, git, put := gitLab(t)
		put(backup1)
		git("branch", "--unset-upstream")
		head := git("rev-parse", "HEAD")
		contains(t, "backup", f.must("backup", "notes").errOut, "not committed", "has no upstream")
		git("checkout", "--quiet", "--detach")
		contains(t, "detached", f.must("backup", "notes").errOut, "not committed", "isn't on a branch")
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
		contains(t, "backup", f.must("backup", "notes").errOut, "inside a bigger git repository")
		if git("rev-parse", "HEAD") != head {
			t.Error("committed to the repository around the homelab")
		}
	})
}

// hl leaves a merge or revert of the user's alone: aborting a merge deletes what was staged meanwhile.
func TestBackupDuringMerge(t *testing.T) {
	for _, op := range []string{"merge", "revert"} {
		t.Run(op, func(t *testing.T) {
			f, lab, _, git, put := gitLab(t)
			commit := func(s string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(lab, "file"), []byte(s), 0o644); err != nil {
					t.Fatal(err)
				}
				git("add", "file")
				git("commit", "--quiet", "--message", s)
			}
			commit("base")
			git("checkout", "--quiet", "-b", "other")
			commit("theirs")
			git("checkout", "--quiet", "main")
			commit("ours")
			commit("ours again")
			args := []string{"-C", lab, op, "other"}
			if op == "revert" {
				args[3] = "HEAD~1"
			}
			if err := exec.Command("git", args...).Run(); err == nil {
				t.Fatal("want a conflict")
			}
			put(backup1)
			head := git("rev-parse", "HEAD")
			contains(t, op, f.must("backup", "notes").errOut, "not committed", "is in progress")
			if git("rev-parse", "HEAD") != head {
				t.Error("committed")
			}
			git(op, "--abort")
			if _, err := os.Stat(filepath.Join(lab, inBackups(backup1))); err != nil {
				t.Errorf("the archive is gone after the abort: %v", err)
			}
			git("push", "--quiet")
			f.must("backup", "notes")
			if git("rev-parse", "origin/main") == head {
				t.Error("not pushed after the abort")
			}
		})
	}
}

// Commits hl didn't make are the user's to push.
func TestBackupPushesOnlyItsOwn(t *testing.T) {
	for _, message := range []string{"wip", "chore: back up by hand"} {
		t.Run(message, func(t *testing.T) {
			f, lab, remote, git, put := gitLab(t)
			if err := os.WriteFile(filepath.Join(lab, "private.txt"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			git("add", "private.txt")
			git("commit", "--quiet", "--message", message)
			put(backup1)
			r := f.must("backup", "notes")
			contains(t, "backup", r.out, "committed the backups of notes")
			contains(t, "backup", r.errOut, "not pushed", "commits that hl didn't make")
			if got := git("--git-dir", remote, "rev-list", "--count", "main"); got != "1" {
				t.Errorf("the remote has %s commits, want 1", got)
			}
			git("push", "--quiet")
			put(backup2)
			lacks(t, "after the push", f.must("backup", "notes").errOut, "warning")
			if got := git("--git-dir", remote, "rev-list", "--count", "main"); got != "4" {
				t.Errorf("the remote has %s commits, want 4", got)
			}
		})
	}
}

// The push goes to the upstream only, whatever push.default, other branches and tags say.
func TestBackupPushesToUpstream(t *testing.T) {
	f, _, remote, git, put := gitLab(t)
	git("push", "--quiet", "origin", "main:lab", "main:other")
	git("fetch", "--quiet")
	git("branch", "--quiet", "--set-upstream-to", "origin/lab")
	git("branch", "other")
	git("config", "push.default", "matching")
	git("config", "push.followTags", "true")
	git("tag", "--annotate", "--message", "mine", "mine")
	start := git("rev-parse", "HEAD")
	put(backup1)
	lacks(t, "backup", f.must("backup", "notes").errOut, "warning")
	if got := git("--git-dir", remote, "rev-parse", "lab"); got != git("rev-parse", "HEAD") || got == start {
		t.Errorf("lab is at %s", got)
	}
	if got := git("--git-dir", remote, "rev-parse", "main"); got != start {
		t.Error("pushed to main too")
	}
	if got := git("--git-dir", remote, "tag"); got != "" {
		t.Errorf("pushed the tag %s", got)
	}
}

func TestBackupPushRejected(t *testing.T) {
	f, _, remote, git, put := gitLab(t)
	clone := filepath.Join(f.home, "clone")
	git("clone", "--quiet", remote, clone)
	git("-C", clone, "-c", "user.name=O", "-c", "user.email=o@example.com", "commit", "--quiet", "--allow-empty", "--message", "elsewhere")
	git("-C", clone, "push", "--quiet")
	put(backup1)
	contains(t, "rejected", f.must("backup", "notes").errOut, "committed but not pushed", "rejected", "git pull --rebase")
	git("pull", "--quiet", "--rebase")
	put(backup2)
	lacks(t, "after the pull", f.must("backup", "notes").errOut, "warning")
	if git("rev-parse", "origin/main") != git("rev-parse", "HEAD") {
		t.Error("not pushed after the pull")
	}
}

// Run from a git hook, say, hl inherits variables that name another repository.
func TestBackupIgnoresGitEnv(t *testing.T) {
	f, _, _, git, put := gitLab(t)
	other := filepath.Join(f.home, "other")
	git("init", "--quiet", "--initial-branch=main", other)
	put(backup1)
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	r := f.must("backup", "notes")
	for _, v := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_LITERAL_PATHSPECS"} {
		_ = os.Unsetenv(v)
	}
	lacks(t, "backup", r.errOut, "warning")
	if got := git("show", "--name-only", "--format=", "origin/main"); got != inBackups(backup1) {
		t.Errorf("committed: %s", got)
	}
}

func TestGitEnv(t *testing.T) {
	t.Setenv("SSH_ASKPASS", "")
	t.Setenv("GIT_DIR", "/elsewhere")
	env := strings.Join(gitEnv([]string{"GIT_DIR"}, false), "\n")
	contains(t, "no terminal", env, "GIT_TERMINAL_PROMPT=0", "SSH_ASKPASS=false", "SSH_ASKPASS_REQUIRE=force")
	lacks(t, "no terminal", env, "GIT_DIR=")
	lacks(t, "terminal", strings.Join(gitEnv(nil, true), "\n"), "GIT_TERMINAL_PROMPT=0", "SSH_ASKPASS_REQUIRE")
	t.Setenv("SSH_ASKPASS", "/my/askpass")
	lacks(t, "own askpass", strings.Join(gitEnv(nil, false), "\n"), "SSH_ASKPASS=false")
}

func TestWithoutLogin(t *testing.T) {
	for in, want := range map[string]string{
		"https://me:token@example.com/lab.git": "https://example.com/lab.git",
		"https://token@example.com/lab.git":    "https://example.com/lab.git",
		"git@example.com:me/lab.git":           "git@example.com:me/lab.git",
		"ssh://git@example.com/me/lab.git":     "ssh://git@example.com/me/lab.git",
		"/srv/lab.git":                         "/srv/lab.git",
	} {
		if got := withoutLogin(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
