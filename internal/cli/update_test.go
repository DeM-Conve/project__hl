package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/version"
)

// updateWorld is a fake world with the real git and go, an upstream repo holding a tiny hl
// module, a clone of it as the checkout, and a file standing in for the running binary.
type updateWorld struct {
	*fake
	upstream, checkout, exe string
}

func newUpdateWorld(t *testing.T) *updateWorld {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("hl update is refused on Windows")
	}
	tools := map[string]string{}
	for _, n := range []string{"git", "go"} {
		p, err := exec.LookPath(n)
		if err != nil {
			t.Skip("needs", n)
		}
		tools[n] = p
	}
	// Go's caches stay where they are; newFake moves HOME.
	for _, k := range []string{"GOCACHE", "GOPATH", "GOMODCACHE"} {
		out, err := exec.Command(tools["go"], "env", k).Output()
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(k, strings.TrimSpace(string(out)))
	}
	f := newFake(t)
	_ = os.Remove(filepath.Join(f.bin, "git"))
	for n, p := range tools {
		if err := os.Symlink(p, filepath.Join(f.bin, n)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CGO_ENABLED", "0")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "t")
		t.Setenv("GIT_"+who+"_EMAIL", "t@example.com")
	}
	w := &updateWorld{fake: f,
		upstream: filepath.Join(f.home, "upstream"),
		checkout: filepath.Join(f.home, "my checkout"),
		exe:      filepath.Join(f.home, "my bin", "hl"),
	}
	for _, d := range []string{w.upstream, filepath.Dir(w.exe)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	w.write(w.exe, "old hl")
	w.git(w.upstream, "init", "--quiet")
	w.git(w.upstream, "symbolic-ref", "HEAD", "refs/heads/main")
	w.commit("one")
	w.git(f.home, "clone", "--quiet", w.upstream, w.checkout)

	oldExe, oldDir, oldVersion, oldCommit := executable, checkoutDir, version.Version, version.Commit
	t.Cleanup(func() {
		executable, checkoutDir, version.Version, version.Commit = oldExe, oldDir, oldVersion, oldCommit
	})
	executable = func() (string, error) { return w.exe, nil }
	checkoutDir = func() string { return w.checkout }
	version.Version, version.Commit = "dev", w.head(w.checkout)
	return w
}

func (w *updateWorld) write(path, body string) {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		w.t.Fatal(err)
	}
}

func (w *updateWorld) git(dir string, args ...string) string {
	w.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (w *updateWorld) head(dir string) string { return w.git(dir, "rev-parse", "HEAD")[:12] }

// commit makes upstream's hl print "hl <v>".
func (w *updateWorld) commit(v string) {
	w.t.Helper()
	w.write(filepath.Join(w.upstream, "go.mod"), "module github.com/DeM-Conve/project__hl\n\ngo 1.21\n")
	w.write(filepath.Join(w.upstream, "cmd", "hl", "main.go"), "package main\n\nimport \"os\"\n\nfunc main() { os.Stdout.WriteString(\"hl "+v+"\\n\") }\n")
	w.git(w.upstream, "add", "-A")
	w.git(w.upstream, "commit", "--quiet", "-m", v)
}

func (w *updateWorld) unchanged(r result, code int, want ...string) {
	w.t.Helper()
	if r.code != code {
		w.t.Errorf("want exit %d: %s", code, r)
	}
	contains(w.t, "update", r.out+r.errOut, want...)
	if got := w.read(w.exe); got != "old hl" {
		w.t.Errorf("the binary was replaced:\n%s", r)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(w.exe), ".hl-update-*")); len(left) > 0 {
		w.t.Errorf("left behind: %v", left)
	}
}

func TestUpdateFromCheckout(t *testing.T) {
	w := newUpdateWorld(t)
	w.unchanged(w.must("update"), 0, "hl is up to date")

	w.commit("two")
	r := w.must("upgrade")
	contains(t, "upgrade", r.out, "updated", "to   hl two", "hl up")
	out, err := exec.Command(w.exe).Output()
	if err != nil || string(out) != "hl two\n" {
		t.Errorf("new binary: %q %v", out, err)
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(w.exe), ".hl-update-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
	// It never touches a homelab or Docker.
	if c := w.calls(); len(c) > 0 {
		t.Errorf("docker was called: %v", c)
	}
}

func TestUpdateLeavesHLAlone(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(w *updateWorld)
		want  string
	}{
		{"uncommitted", func(w *updateWorld) { w.write(filepath.Join(w.checkout, "go.mod"), "mine\n") }, "has uncommitted changes in 1 file"},
		{"branch", func(w *updateWorld) {
			w.git(w.checkout, "switch", "--quiet", "-c", "feat", "--track", "origin/main")
		}, "is on branch feat, not the default branch"},
		{"no upstream", func(w *updateWorld) { w.git(w.checkout, "switch", "--quiet", "-c", "local") }, "has no upstream"},
		{"detached", func(w *updateWorld) { w.git(w.checkout, "switch", "--quiet", "--detach") }, "isn't on a branch"},
		{"diverged", func(w *updateWorld) {
			w.git(w.checkout, "commit", "--quiet", "--allow-empty", "-m", "mine")
		}, "git pull failed"},
		{"build fails", func(w *updateWorld) {
			w.write(filepath.Join(w.upstream, "cmd", "hl", "main.go"), "package main\n\nbroken\n")
			w.git(w.upstream, "commit", "--quiet", "-am", "broken")
		}, "is unchanged"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newUpdateWorld(t)
			w.commit("two")
			c.setup(w)
			branch := w.git(w.checkout, "rev-parse", "--abbrev-ref", "HEAD")
			w.unchanged(w.hl("update"), 1, "hl not updated", c.want)
			if now := w.git(w.checkout, "rev-parse", "--abbrev-ref", "HEAD"); now != branch {
				t.Errorf("branch switched: %s -> %s", branch, now)
			}
		})
	}
}

func TestUpdateWithoutCheckout(t *testing.T) {
	f := newFake(t)
	oldDir, oldVersion := checkoutDir, version.Version
	t.Cleanup(func() { checkoutDir, version.Version = oldDir, oldVersion })
	checkoutDir = func() string { return "" }
	version.Version = "dev"
	r := f.hl("update")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "update", r.errOut, "local build", "go install github.com/DeM-Conve/project__hl/cmd/hl@latest")
	// A release without Go says what else to do.
	version.Version = "v0.1.0"
	r = f.hl("update")
	contains(t, "update", r.errOut, "go not found", "releases")
}

func TestSourceCheckout(t *testing.T) {
	// The tests are built from a checkout (unless with -trimpath or from an archive).
	dir := sourceCheckout()
	if dir != "" && !exists(filepath.Join(dir, "internal", "cli", "update.go")) {
		t.Errorf("checkout = %s", dir)
	}
}

// Without a checkout, a build that isn't newer never replaces hl.
func TestUpdateNeverDowngrades(t *testing.T) {
	w := newUpdateWorld(t)
	w.commit("v0.1.0")
	build := func(tmp string) *exec.Cmd {
		c := exec.Command("go", "build", "-o", filepath.Join(tmp, "hl"), "./cmd/hl")
		c.Dir = w.upstream
		return c
	}
	for _, old := range []string{"v0.2.0", "v0.1.1-0.20261201000000-abcdef123456", "v0.1.0+dirty"} {
		version.Version = old
		if err := replace(context.Background(), w.exe, "", true, build); err != nil {
			t.Fatal(err)
		}
		if got := w.read(w.exe); got != "old hl" {
			t.Fatalf("%s was replaced by v0.1.0", old)
		}
	}
	version.Version = "v0.0.9"
	if err := replace(context.Background(), w.exe, "", true, build); err != nil {
		t.Fatal(err)
	}
	if got := w.read(w.exe); got == "old hl" {
		t.Error("an older hl was kept")
	}
}
