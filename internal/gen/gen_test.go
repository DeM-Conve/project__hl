package gen

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
)

var model = &compose.Model{
	Services: map[string]compose.Service{
		"frontend": {Ports: []compose.Port{{Target: 80}}, Networks: map[string]json.RawMessage{"default": nil, "internal": nil}},
		"db":       {},
	},
	Volumes: map[string]compose.Volume{
		"pgdata": {},
		"shared": {External: true},
		"nfs":    {Driver: "local", DriverOpts: map[string]string{"type": "nfs"}},
	},
}

func TestOverridePath(t *testing.T) {
	out, dirs, err := Override(App{Name: "my-app.io", Routing: config.RoutingPath, Prefix: "/my-app.io",
		Host: "localhost", Service: "frontend", Port: 80, Network: "hl-proxy", DataDir: "/lab/data/my-app.io"}, model)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ports: !reset []",
		"      default: {}\n      internal: {}\n      hl-proxy: {}\n",
		"traefik.http.routers.my-app-io.rule: 'Path(`/my-app.io`) || PathPrefix(`/my-app.io/`)'",
		`redirectregex.regex: '^(https?://[^/]+/my-app\.io)$$'`,
		"redirectregex.replacement: '$${1}/'",
		"stripprefix.prefixes: '/my-app.io'",
		"device: '/lab/data/my-app.io/pgdata'",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("override is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "shared:") || strings.Contains(out, "nfs:") {
		t.Errorf("external and custom-driver volumes must be left alone:\n%s", out)
	}
	if len(dirs) != 1 || dirs[0] != "/lab/data/my-app.io/pgdata" {
		t.Errorf("dirs = %v", dirs)
	}
}

func TestOverrideHostAndNone(t *testing.T) {
	out, _, err := Override(App{Name: "blog", Routing: config.RoutingHost, Host: "blog.localhost",
		Service: "frontend", Port: 8080, Network: "hl-proxy", DataDir: "/d"}, model)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "rule: 'Host(`blog.localhost`)'") || strings.Contains(out, "stripprefix") {
		t.Errorf("host routing:\n%s", out)
	}
	if !strings.Contains(out, "loadbalancer.server.port: '8080'") {
		t.Errorf("port label:\n%s", out)
	}
	out, _, _ = Override(App{Name: "db", Routing: config.RoutingNone, DataDir: "/d"}, model)
	if strings.Contains(out, "services:") || strings.Contains(out, "traefik") {
		t.Errorf("routing none must not touch services:\n%s", out)
	}
	if _, _, err := Override(App{Name: "x", Routing: config.RoutingHost, Service: "missing"}, model); err == nil {
		t.Error("a missing service should be an error")
	}
}

func TestProxy(t *testing.T) {
	out := Proxy(config.Proxy{Bind: "0.0.0.0", Port: 8080, Domain: "lab.example", Network: "hl-proxy", Subnet: "10.123.0.0/16", Image: "traefik:v3.6", Project: "hl-proxy"},
		ProxyFiles{Static: "/lab/generated/proxy/traefik.yml", Hash: "abc"})
	for _, want := range []string{"'0.0.0.0:8080:80'", "'/lab/generated/proxy/traefik.yml:/etc/traefik/traefik.yml:ro'", "subnet: '10.123.0.0/16'", "healthcheck:", "hl.static-config: 'abc'"} {
		if !strings.Contains(out, want) {
			t.Errorf("proxy is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "command:") || strings.Contains(out, "api@internal") {
		t.Errorf("Traefik's settings belong in the static config file, not flags:\n%s", out)
	}
	p := config.Proxy{Bind: "::1", Port: 8080, Domain: "lab.example", Network: "hl-proxy", Image: "traefik:v3.6", Project: "hl-proxy"}
	if out := Proxy(p, ProxyFiles{Static: "/lab/traefik.yml"}); !strings.Contains(out, "'[::1]:8080:80'") {
		t.Errorf("IPv6 bind needs brackets:\n%s", out)
	}
}

// A homelab path with `$` (lab$USER) is mounted as it is, not interpolated by compose.
func TestEscapesDollarInHomelabPaths(t *testing.T) {
	out := Proxy(config.Proxy{Bind: "127.0.0.1", Port: 80, Network: "hl-proxy", Image: "traefik:v3.6", Project: "hl-proxy"},
		ProxyFiles{Static: "/home/u/lab$USER/generated/proxy/traefik.yml"})
	if want := "'/home/u/lab$$USER/generated/proxy/traefik.yml:/etc/traefik/traefik.yml:ro'"; !strings.Contains(out, want) {
		t.Errorf("missing %q:\n%s", want, out)
	}
	m := &compose.Model{Volumes: map[string]compose.Volume{"db": {}}}
	out, dirs, err := Override(App{Name: "a", Routing: config.RoutingNone, DataDir: "/home/u/lab$USER/data/a"}, m)
	if err != nil {
		t.Fatal(err)
	}
	if want := "device: '/home/u/lab$$USER/data/a/db'"; !strings.Contains(out, want) || dirs[0] != "/home/u/lab$USER/data/a/db" {
		t.Errorf("missing %q (dirs %v):\n%s", want, dirs, out)
	}
}

// The backup service's /backups bind mount is declared again with create_host_path: false, so a
// missing folder (an unmounted drive) stops the container instead of Docker making it as root.
func TestOverrideBackupMount(t *testing.T) {
	backup := compose.Service{
		Labels:  map[string]string{"backup.contract": "1"},
		Volumes: []compose.Mount{{Type: "volume", Source: "x", Target: "/x"}, {Type: "bind", Source: "/media/drive/it's/notes", Target: "/backups"}},
	}
	m := &compose.Model{Services: map[string]compose.Service{"web": {Ports: []compose.Port{{Target: 80}}}, "backup": backup}}
	for _, routing := range []string{config.RoutingPath, config.RoutingNone} {
		out, _, err := Override(App{Name: "notes", Routing: routing, Prefix: "/notes", Service: "web", Port: 80, Network: "hl-proxy", DataDir: "/d"}, m)
		if err != nil {
			t.Fatal(err)
		}
		want := "  backup:\n" + NoScheduler + "    volumes:\n      - type: bind\n        source: '/media/drive/it''s/notes'\n        target: '/backups'\n" +
			"        bind:\n          create_host_path: false\n"
		if !strings.Contains(out, want) || strings.Count(out, "services:") != 1 {
			t.Errorf("%s: override:\n%s", routing, out)
		}
	}

	// Without a bind mount at /backups only its scheduler is off; without the contract label it is
	// an ordinary service, left alone.
	for _, c := range []struct {
		svc  compose.Service
		want string
	}{
		{compose.Service{Labels: backup.Labels, Volumes: backup.Volumes[:1]}, header + "services:\n  backup:\n" + NoScheduler},
		{compose.Service{Volumes: backup.Volumes}, header},
		{compose.Service{Labels: backup.Labels, Deploy: compose.Deploy{Replicas: new(int)}},
			header + "services:\n  backup:\n" + NoScheduler + "    deploy:\n      replicas: 0\n"},
	} {
		m.Services["backup"] = c.svc
		if out, _, _ := Override(App{Name: "notes", Routing: config.RoutingNone}, m); out != c.want {
			t.Errorf("override:\n%s\nwant\n%s", out, c.want)
		}
	}
}
