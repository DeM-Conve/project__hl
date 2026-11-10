package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/config"
)

func TestLeaves(t *testing.T) {
	html := func(body string) *response {
		return &response{code: 200, ctype: "text/html; charset=utf-8", body: []byte(body)}
	}
	for _, c := range []struct {
		r    *response
		want string
	}{
		{&response{code: 302, location: "/login"}, "redirects to /login"},
		{&response{code: 302, location: "/app/login"}, ""},
		{&response{code: 301, location: "/app"}, ""},
		{&response{code: 302, location: "login"}, ""},
		{&response{code: 302, location: "https://accounts.example.com/auth"}, ""},
		{&response{code: 302, location: "http://localhost/login"}, "redirects to /login"},
		{&response{code: 302, location: "http://localhost:8080/app/x"}, ""},
		{html(`<a href="/app/x">x</a><script src='/app/s.js'></script>`), ""},
		{html(`<link href="//cdn.example.com/x.css"><img src="https://x/y.png">`), ""},
		{html(`<link rel="stylesheet" href="/static/app.css">`), "links to /static/app.css"},
		{html(`<form action=/submit>`), "links to /submit"},
		{html(`<a href="/apple">`), "links to /apple"},
		{&response{code: 200, ctype: "application/json", body: []byte(`{"href":"/x"}`)}, ""},
		{&response{code: 404, ctype: "text/html", body: []byte(`<a href="/x">`)}, ""},
	} {
		if got := leaves(c.r, "localhost", "/app"); got != c.want {
			t.Errorf("%d %s %q: leaves = %q, want %q", c.r.code, c.r.location, c.r.body, got, c.want)
		}
	}
}

// proxyServer is a stand-in for Traefik: known routes answer as the apps
// would, anything else gets Traefik's own 404.
func proxyServer(t *testing.T, routes map[string]http.HandlerFunc) {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, h := range routes {
			host, path, _ := strings.Cut(k, "|")
			if r.Host == host && (path == "" || strings.HasPrefix(r.URL.Path, path)) {
				h(w, r)
				return
			}
		}
		http.NotFound(w, r) // Traefik: "404 page not found", text/plain, no Server header
	}))
	t.Cleanup(s.Close)
	probeAddr = func(*config.Config) string { return s.Listener.Addr().String() }
}

func TestStatusReach(t *testing.T) {
	f := newFake(t)
	apps := []string{"good", "redir", "links", "badport", "starting", "noroute", "own404", "hosted", "stopped"}
	yml := "apps:\n"
	var lines []string
	for _, n := range apps {
		dir := f.app(n, apiModel)
		extra := ""
		if n == "hosted" {
			extra = ", routing: host"
		}
		yml += fmt.Sprintf("  %s: {path: '%s'%s}\n", n, dir, extra)
	}
	lab := f.lab("lab", yml)
	lines = append(lines, ctr("hl-proxy", "traefik", "running", "Up (healthy)", filepath.Join(lab, ".hl", "proxy", "compose.yml")))
	for _, n := range apps {
		status, state := "Up 1 minute", "running"
		switch n {
		case "starting":
			status = "Up 2 seconds (health: starting)"
		case "stopped":
			status, state = "Exited (0)", "exited"
		}
		lines = append(lines, ctr("hl-"+n, "api", state, status, filepath.Join(lab, ".hl", n, "override.yml")))
	}
	f.containers(lines...)
	page := func(code int, body string, hdr ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			for i := 0; i+1 < len(hdr); i += 2 {
				w.Header().Set(hdr[i], hdr[i+1])
			}
			w.WriteHeader(code)
			_, _ = fmt.Fprint(w, body)
		}
	}
	proxyServer(t, map[string]http.HandlerFunc{
		"localhost|/good/":    page(200, `<a href="/good/about">`, "Content-Type", "text/html"),
		"localhost|/redir/":   page(302, "", "Location", "/login"),
		"localhost|/links/":   page(200, `<script src="/static/app.js"></script>`, "Content-Type", "text/html"),
		"localhost|/badport/": page(502, "Bad Gateway"),
		"localhost|/own404/":  page(404, "<h1>Not Found</h1>", "Server", "nginx", "Content-Type", "text/html"),
		"hosted.localhost|":   page(200, "hi"),
	})

	r := f.must("status")
	// Columns: APP STATE HEALTH REACH URL FOLDER, compared without the padding.
	rows := map[string]string{}
	for _, l := range strings.Split(r.out, "\n") {
		if fs := strings.Fields(l); len(fs) > 0 {
			rows[fs[0]] = strings.Join(fs, " ")
		}
	}
	for n, want := range map[string]string{
		"APP":      "APP STATE HEALTH REACH URL",
		"good":     "good up 1/1 - ok 200 http://localhost/good/",
		"redir":    "redir up 1/1 - links leave /redir",
		"links":    "links up 1/1 - links leave /links",
		"badport":  "badport up 1/1 - bad gateway",
		"starting": "starting up 1/1 starting: api starting http",
		"noroute":  "noroute up 1/1 - no route http",
		"own404":   "own404 up 1/1 - ok 404",
		"hosted":   "hosted up 1/1 - ok 200 http://hosted.localhost/",
		"stopped":  "stopped partial 0/1 unhealthy: api exited - http",
	} {
		if !strings.HasPrefix(rows[n], want) {
			t.Errorf("status row %q, want %q", rows[n], want)
		}
	}
	contains(t, "status hints", r.out,
		"redir: it redirects to /login, outside /redir", "`hl set redir routing=host`",
		"links: it links to /static/app.js",
		"badport: the app doesn't answer on the port hl forwards to",
		"noroute: the proxy has no route")
	lacks(t, "status hints", r.out, "good:", "own404:", "hosted:")

	// doctor: a problem line per app that doesn't answer; links outside the prefix warn.
	r = f.hl("doctor")
	contains(t, "doctor", r.out, "✓ app good answers at http://localhost/good/ (ok 200)",
		"✗ app badport at http://localhost/badport/: bad gateway", "✗ app noroute at http://localhost/noroute/: no route",
		"! app redir at http://localhost/redir/: links leave /redir")
}

// up --wait waits until the proxy routes the app (Traefik adds the route a
// moment after the container is healthy).
func TestUpWaitWaitsForRoute(t *testing.T) {
	f := newFake(t)
	dir := f.app("blog", apiModel)
	lab := f.lab("lab", "apps:\n  blog: {path: '"+dir+"'}\n")
	f.containers(ctr("hl-proxy", "traefik", "running", "Up", filepath.Join(lab, ".hl", "proxy", "compose.yml")),
		ctr("hl-blog", "api", "running", "Up", filepath.Join(lab, ".hl", "blog", "override.yml")))
	var hits atomic.Int32
	proxyServer(t, map[string]http.HandlerFunc{
		"localhost|/blog/": func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) < 3 {
				http.NotFound(w, r)
				return
			}
			_, _ = fmt.Fprint(w, "ok")
		},
	})
	r := f.must("up", "--wait")
	contains(t, "up --wait", r.out, "waiting for the proxy to route", "ok 200")
	if hits.Load() < 3 {
		t.Errorf("probed %d times; want it to wait for the route", hits.Load())
	}
}
