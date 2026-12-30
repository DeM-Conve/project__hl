package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

const movedModel = `{"services":{"web":{"ports":[{"target":80}]}},"volumes":{"pgdata":{},"own":{"driver_opts":{"type":"nfs","device":":/x"}}}}`

// movedVolumes is a homelab whose Docker volumes still point at its old folder.
func movedVolumes(t *testing.T) (f *fake, lab string) {
	t.Helper()
	f = newFake(t)
	blog := f.app("blog", movedModel)
	lab = f.lab("lab", "apps:\n  blog: {path: '"+blog+"'}\n")
	return f, lab
}

// A moved homelab: a volume still pointing at the old data folder is removed (after the app's
// containers) so `up` re-creates it on the new one. The app's own volumes are left alone.
func TestUpRepointsMovedVolumes(t *testing.T) {
	f, lab := movedVolumes(t)
	want := filepath.Join(lab, "apps", "blog", "data", "pgdata")
	f.containers(ctr("hl-blog", "web", "exited", "Exited (0)", filepath.Join(lab, "apps", "blog", "generated", "override.yml")))
	f.on(rule{Match: []string{"volume ls", "label=com.docker.compose.project=hl-blog"}, Stdout: "hl-blog_pgdata\tpgdata\nhl-blog_own\town\n"})
	f.on(rule{Match: []string{"volume inspect"}, Stdout: "hl-blog_pgdata\t/old place/lab/apps/blog/data/pgdata\n"})

	r := f.must("up", "blog")
	contains(t, "up", r.out, "volume hl-blog_pgdata pointed to /old place/lab/apps/blog/data/pgdata", "re-created on "+want)
	var order []string
	for _, c := range f.calls() {
		s := c.String()
		switch {
		case strings.Contains(s, "--project-name hl-blog") && strings.HasSuffix(s, " down"):
			order = append(order, "down")
		case strings.HasPrefix(s, "docker volume rm"):
			order = append(order, s)
		case strings.Contains(s, "--project-name hl-blog") && strings.Contains(s, "up --detach"):
			order = append(order, "up")
		}
	}
	if strings.Join(order, "|") != "down|docker volume rm hl-blog_pgdata|up" {
		t.Errorf("want down, rm of hl's volume only, then up: %q", order)
	}
	lacks(t, "inspect", f.find("volume inspect")[0].String(), "hl-blog_own")
}

// Docker refuses to remove it (another container uses it): an error naming that, and no up.
func TestUpStopsWhenAMovedVolumeIsInUse(t *testing.T) {
	f, _ := movedVolumes(t)
	f.on(rule{Match: []string{"volume ls"}, Stdout: "hl-blog_pgdata\tpgdata\n"})
	f.on(rule{Match: []string{"volume inspect"}, Stdout: "hl-blog_pgdata\t/old/apps/blog/data/pgdata\n"})
	f.on(rule{Match: []string{"volume rm"}, Stderr: "Error response from daemon: volume is in use\n", Exit: 1})
	f.on(rule{Match: []string{"ps --all --filter volume=hl-blog_pgdata"}, Stdout: "some-box\n"})
	r := f.hl("up", "blog")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "refused rm", r.errOut, "still points to", "some-box")
	if u := f.find("--project-name hl-blog", "up --detach"); len(u) != 0 {
		t.Errorf("started anyway: %v", u)
	}
}
