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
		Host: "localhost", Service: "frontend", Port: 80, Network: "hl-proxy", DataDir: "/lab/data/my-app.io", Homelab: "lab", Project: "hl-lab-my-app-io"}, model)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"ports: !reset []",
		"      default: {}\n      internal: {}\n      hl-proxy: {}\n",
		"traefik.http.routers.hl-lab-my-app-io.rule: 'Path(`/my-app.io`) || PathPrefix(`/my-app.io/`)'",
		// One below Traefik's default (the rule's length): a proxy of an older hl prefers its own route.
		"traefik.http.routers.hl-lab-my-app-io.priority: '46'",
		"traefik.http.routers.hl-lab-my-app-io.middlewares: 'hl-lab-my-app-io-slash,hl-lab-my-app-io-strip'",
		"traefik.http.services.hl-lab-my-app-io.loadbalancer.server.port: '80'",
		// Every service is labelled with the homelab, routed or not.
		"  db:\n    labels:\n      hl.homelab: 'lab'\n",
		"    labels:\n      hl.homelab: 'lab'\n      traefik.enable: 'true'\n",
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
	out, _, _ = Override(App{Name: "db", Routing: config.RoutingNone, DataDir: "/d", Homelab: "_default"}, model)
	if strings.Contains(out, "traefik") || strings.Contains(out, "ports:") || strings.Contains(out, "networks:") ||
		strings.Count(out, "hl.homelab: '_default'") != 2 {
		t.Errorf("routing none only labels the services:\n%s", out)
	}
	if _, _, err := Override(App{Name: "x", Routing: config.RoutingHost, Service: "missing"}, model); err == nil {
		t.Error("a missing service should be an error")
	}
}

func TestProxy(t *testing.T) {
	out := Proxy(config.Proxy{Bind: "0.0.0.0", Port: 8080, Domain: "lab.example", Network: "hl-proxy", Subnet: "10.123.0.0/16", Image: "traefik:v3.6", Project: "hl-proxy"},
		ProxyFiles{Static: "/lab/.hl/proxy/traefik.yml", Hash: "abc"})
	for _, want := range []string{"'0.0.0.0:8080:80'", "'/lab/.hl/proxy/traefik.yml:/etc/traefik/traefik.yml:ro'", "subnet: '10.123.0.0/16'", "healthcheck:", "hl.static-config: 'abc'"} {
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
		want := "  backup:\n    labels:\n      hl.homelab: ''\n    volumes:\n      - type: bind\n        source: '/media/drive/it''s/notes'\n        target: '/backups'\n" +
			"        bind:\n          create_host_path: false\n"
		if !strings.Contains(out, want) || strings.Count(out, "services:") != 1 {
			t.Errorf("%s: override:\n%s", routing, out)
		}
	}

	// Without the contract label, or without a bind mount at /backups: left alone.
	for _, svc := range []compose.Service{
		{Volumes: backup.Volumes},
		{Labels: backup.Labels, Volumes: backup.Volumes[:1]},
	} {
		m.Services["backup"] = svc
		out, _, _ := Override(App{Name: "notes", Routing: config.RoutingNone}, m)
		if strings.Contains(out, "create_host_path") || strings.Contains(out, "volumes:\n      - ") {
			t.Errorf("override:\n%s", out)
		}
	}
}
