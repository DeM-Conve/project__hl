package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oldLab is a homelab as an earlier hl left it: .hl/ with the lock, an app's and the proxy's
// files, and a .gitignore that names it.
func oldLab(t *testing.T) (f *fake, lab string) {
	t.Helper()
	f = newFake(t)
	lab = f.lab("lab", "apps:\n  blog: {path: '"+f.app("blog", webModel2)+"'}\n")
	for file, body := range map[string]string{
		".hl/.lock": "", ".hl/blog/builds.json": "{}", ".hl/proxy/compose.yml": "", ".hl/proxy/traefik.yml": "",
		".gitignore": "data/\n.hl/\n",
	} {
		p := filepath.Join(lab, file)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return f, lab
}

func linked(lab string) bool {
	to, err := os.Readlink(filepath.Join(lab, ".hl"))
	return err == nil && to == "generated"
}

func TestOldStateFolderMoves(t *testing.T) {
	f, lab := oldLab(t)
	proxy := ctr("hl-proxy", "traefik", "running", "Up", filepath.Join(lab, ".hl", "proxy", "compose.yml"))
	f.containers(proxy, ctr("hl-blog", "web", "running", "Up", "/apps/blog/compose.yml,"+filepath.Join(lab, ".hl", "blog", "override.yml")))

	r := f.must("status")
	contains(t, "note", r.errOut, "renamed .hl/ to generated/", "hl up")
	lacks(t, "status", r.out, "another homelab")
	if !linked(lab) {
		t.Fatal("no link under the old name")
	}
	if got := f.read(filepath.Join(lab, "generated", "blog", "builds.json")); got != "{}" {
		t.Errorf("builds.json = %q", got)
	}
	contains(t, "gitignore", f.read(filepath.Join(lab, ".gitignore")), "data/\n/generated/\n/.hl\n")
	lacks(t, "second run", f.must("status").errOut, "renamed")

	// The proxy still mounts from the old path: the link stays.
	f.must("up", "blog")
	if !linked(lab) {
		t.Fatal("link removed while the proxy mounts through it")
	}

	// Recreated from the new path: it goes.
	f.rules = nil
	f.containers(ctr("hl-proxy", "traefik", "running", "Up", filepath.Join(lab, "generated", "proxy", "compose.yml")))
	f.must("up")
	if _, err := os.Lstat(filepath.Join(lab, ".hl")); err == nil {
		t.Error("the old name is still there")
	}
}

// Containers started before the rename are still this homelab's, without the link too.
func TestOldPathsAreOwn(t *testing.T) {
	f := newFake(t)
	lab := f.lab("lab", "apps:\n  blog: {path: '"+f.app("blog", webModel2)+"'}\n")
	f.containers(ctr("hl-blog", "web", "running", "Up", filepath.Join(lab, ".hl", "blog", "override.yml")))
	f.on(rule{Match: []string{"ps -a --filter"}, Stdout: "hl-proxy-traefik-1|" + filepath.Join(lab, ".hl", "proxy") + "\n"})
	f.must("up")
	f.must("down")
}

func TestOldStateFolderLeftAlone(t *testing.T) {
	f, lab := oldLab(t)
	// generated/ with someone's files: hl moves nothing into it, and only what writes there fails.
	mine := filepath.Join(lab, "generated", "site", "index.html")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.must("status")
	r := f.hl("up")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "foreign", r.errOut, "hl didn't generate")
	if linked(lab) {
		t.Error("moved anyway")
	}
}

// Without an old folder too: down, status and logs work, and nothing is written there.
func TestForeignGeneratedFolder(t *testing.T) {
	f := newFake(t)
	lab := f.lab("lab", "apps:\n  blog: {path: '"+f.app("blog", webModel2)+"'}\n")
	mine := filepath.Join(lab, "generated", "blog", "page.html")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mine, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := f.hl("up"); r.code != 1 || !strings.Contains(r.errOut, "hl didn't generate") {
		t.Fatalf("up: %s", r)
	}
	f.containers(ctr("hl-blog", "web", "running", "Up", ""), ctr("hl-proxy", "traefik", "running", "Up", ""))
	f.must("status")
	f.must("logs", "blog")
	f.must("logs")
	f.must("logs", "proxy")
	f.must("set", "env.TZ=UTC")
	f.must("down")
	f.must("remove", "blog")
	var left []string
	_ = filepath.WalkDir(filepath.Join(lab, "generated"), func(p string, d fs.DirEntry, _ error) error {
		if !d.IsDir() {
			left = append(left, p)
		}
		return nil
	})
	if len(left) != 1 || left[0] != mine {
		t.Errorf("generated/ changed: %v", left)
	}
}
