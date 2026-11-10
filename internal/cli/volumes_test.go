package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

// A moved homelab: a volume object still pointing at the old data folder is
// removed (after the app's containers) so `up` re-creates it on the new one.
func TestUpRepointsMovedVolumes(t *testing.T) {
	f := newFake(t)
	lab := filepath.Join(f.home, "lab")
	want := filepath.Join(lab, "data", "blog", "pgdata")
	blog := f.app("blog", `{"services":{"web":{"ports":[{"target":80}]}},"volumes":{"pgdata":{"driver":"local","driver_opts":{"type":"none","o":"bind","device":"`+want+`"}},"own":{}}}`)
	f.lab("lab", "apps:\n  blog: {path: '"+blog+"'}\n")
	f.containers(ctr("hl-blog", "web", "exited", "Exited (0)", filepath.Join(lab, ".hl", "blog", "override.yml")))
	f.on(rule{Match: []string{"volume ls", "label=com.docker.compose.project=hl-blog"}, Stdout: "hl-blog_pgdata\tpgdata\nhl-blog_own\town\n"})
	f.on(rule{Match: []string{"volume inspect"}, Stdout: "hl-blog_pgdata\t/old place/lab/data/blog/pgdata\nhl-blog_own\t/somewhere/else\n"})

	r := f.must("up", "blog")
	contains(t, "up", r.out, "volume hl-blog_pgdata pointed to /old place/lab/data/blog/pgdata", "re-created on "+want)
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

	// Docker refuses (another container uses it): an error naming it, no up.
	f.on(rule{Match: []string{"volume rm"}, Stderr: "Error response from daemon: remove hl-blog_pgdata: volume is in use\n", Exit: 1})
	f.on(rule{Match: []string{"ps --all --filter volume=hl-blog_pgdata"}, Stdout: "some-box\n"})
	// The specific rules go first.
	f.rules = append(f.rules[len(f.rules)-2:], f.rules[:len(f.rules)-2]...)
	f.on(f.rules[0])
	f.reset()
	r = f.hl("up", "blog")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "refused rm", r.errOut, "still points to", "some-box")
	if u := f.find("--project-name hl-blog", "up --detach"); len(u) != 0 {
		t.Errorf("started anyway: %v", u)
	}
}
