package cli

import (
	"path/filepath"
	"testing"
)

// `hl up` recreates a running proxy whose config changed, and leaves an
// up-to-date one alone.
func TestUpRecreatesStaleProxy(t *testing.T) {
	f := newFake(t)
	blog := f.app("blog", webModel2)
	lab := f.lab("lab", "proxy: {port: 8080}\napps:\n  blog: {path: '"+blog+"'}\n")
	proxyLine := ctr("hl-proxy", "traefik", "running", "Up 1 hour", filepath.Join(lab, ".hl", "proxy", "compose.yml")) + "\tabc123"
	f.containers(proxyLine)
	f.on(rule{Match: []string{"--project-name hl-proxy", "config --hash traefik"}, Stdout: "traefik abc123\n"})
	f.must("up", "blog")
	if u := f.find("--project-name hl-proxy", "up --detach"); len(u) != 0 {
		t.Errorf("an up-to-date proxy was recreated: %v", u)
	}

	f2 := newFake(t)
	blog = f2.app("blog", webModel2)
	lab = f2.lab("lab", "proxy: {port: 8080}\napps:\n  blog: {path: '"+blog+"'}\n")
	f2.containers(ctr("hl-proxy", "traefik", "running", "Up 1 hour", filepath.Join(lab, ".hl", "proxy", "compose.yml")) + "\told999")
	f2.on(rule{Match: []string{"--project-name hl-proxy", "config --hash traefik"}, Stdout: "traefik new111\n"})
	f2.on(rule{Match: []string{"ps --filter label=com.docker.compose.project=hl-proxy --format {{.Ports}}"}, Stdout: "127.0.0.1:80->80/tcp\n"})
	checked := 0
	portInUse = func(bind string, port int) bool { checked = port; return false }
	r := f2.must("up", "blog")
	contains(t, "up", r.out, "proxy: config changed, recreating")
	if u := f2.find("--project-name hl-proxy", "up --detach"); len(u) != 1 {
		t.Errorf("a stale proxy wasn't recreated: %v", f2.calls())
	}
	if checked != 8080 {
		t.Errorf("proxy.port changed: the new port must be checked first (checked %d)", checked)
	}
}
