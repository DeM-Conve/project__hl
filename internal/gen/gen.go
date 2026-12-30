// Package gen writes the compose files hl generates: the proxy, and per app
// an override that wires the app to the proxy and keeps its data in the
// homelab folder. The app's own compose files are never edited.
package gen

import (
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

const header = "# " + defaults.GeneratedMark + " from hl.yml on every command - edit hl.yml, not this file.\n"

// proxyNote follows the header in the proxy's files, which are in the homelab.
const proxyNote = "# hl overwrites changes made here. Nothing secret is in it: commit it with the homelab.\n"

// proxyNet is the override's name for the proxy network, unlikely to clash
// with a network of the app's own.
const proxyNet = defaults.OverrideProxyNetworkKey

// App is everything needed to write one app's override.
type App struct {
	Name    string
	Routing string // path, host or none
	Prefix  string // path routing
	Host    string // host routing
	Service string
	Port    int
	Network string // the proxy's Docker network
	DataDir string // volumes are bind-mounted below it
}

// Override is the compose file layered on top of the app's own.
func Override(a App, m *compose.Model) (string, []string, error) {
	var b strings.Builder
	b.WriteString(header)

	// services: the routed one, and the backup service.
	var svcs strings.Builder
	backup := backupService(m)
	if a.Routing != config.RoutingNone {
		svc, ok := m.Services[a.Service]
		if !ok {
			return "", nil, fmt.Errorf("%s: no service %q in its compose files", a.Name, a.Service)
		}
		id := config.ID(a.Name)
		fmt.Fprintf(&svcs, "  %s:\n", a.Service)
		// Reached through the proxy only, so no host port of its own.
		svcs.WriteString("    ports: !reset []\n")
		svcs.WriteString("    networks:\n")
		nets := sortedKeys(svc.Networks)
		if len(nets) == 0 {
			nets = []string{"default"}
		}
		// Listed again so adding the proxy network keeps the ones it already has.
		for _, n := range nets {
			fmt.Fprintf(&svcs, "      %s: {}\n", n)
		}
		fmt.Fprintf(&svcs, "      %s: {}\n", proxyNet)
		svcs.WriteString("    labels:\n")
		for _, l := range labels(id, a) {
			fmt.Fprintf(&svcs, "      %s: %s\n", l[0], quote(l[1]))
		}
		if a.Service == defaults.BackupService && backup != nil {
			writeBackupMount(&svcs, backup) // it serves the app, so it runs
			backup = nil
		}
	}
	if backup != nil {
		fmt.Fprintf(&svcs, "  %s:\n%s", defaults.BackupService, NoScheduler)
		if backup.Deploy.Replicas != nil {
			// Compose refuses a scale that differs from it.
			svcs.WriteString("    deploy:\n      replicas: 0\n")
		}
		writeBackupMount(&svcs, backup)
	}
	if svcs.Len() > 0 {
		b.WriteString("services:\n")
		b.WriteString(svcs.String())
	}
	if a.Routing != config.RoutingNone {
		fmt.Fprintf(&b, "networks:\n  %s:\n    name: %s\n    external: true\n", proxyNet, quote(a.Network))
	}

	// Named volumes become folders in the homelab: data/<app>/<volume>.
	var dirs []string
	var vols strings.Builder
	for _, name := range sortedKeys(m.Volumes) {
		v := m.Volumes[name]
		if !Managed(v) {
			continue // managed elsewhere: leave it as the app defines it
		}
		dir := filepath.Join(a.DataDir, name)
		dirs = append(dirs, dir)
		// Likewise here.
		fmt.Fprintf(&vols, "  %s:\n    driver: local\n    driver_opts:\n      type: none\n      o: bind\n      device: %s\n", name, quote(dollar(dir)))
	}
	if vols.Len() > 0 {
		b.WriteString("volumes:\n")
		b.WriteString(vols.String())
	}
	return b.String(), dirs, nil
}

// NoScheduler, on an app's backup service, keeps its scheduler from running: compose up starts no
// container of it (and removes one that runs) but still builds its image, and compose run works.
const NoScheduler = "    # Backups are made by hl backup only, not on the app's schedule.\n    scale: 0\n"

// OffSchedule reports whether an override (this hl's, or an earlier one's that let the scheduler
// run) is of an app whose backup service only backs up: a container of it is the app's scheduler.
func OffSchedule(override string) bool {
	return strings.Contains(override, NoScheduler) || strings.Contains(override, "  "+defaults.BackupService+":\n    volumes:\n")
}

// backupService is an app's backup-contract service, or nil when it has none.
func backupService(m *compose.Model) *compose.Service {
	svc, ok := m.Services[defaults.BackupService]
	if _, contract := svc.Labels[defaults.BackupContractLabel]; !ok || !contract {
		return nil
	}
	return &svc
}

// writeBackupMount declares the backup folder's bind mount again (compose merges a service's
// volumes by target), with create_host_path: false: when the folder is missing, because the
// drive it is on isn't mounted, the container doesn't start, instead of Docker creating the
// folder on this machine's disk, owned by root. Without a bind mount at defaults.BackupMount it
// writes nothing.
func writeBackupMount(b *strings.Builder, svc *compose.Service) {
	i := slices.IndexFunc(svc.Volumes, func(v compose.Mount) bool {
		return v.Type == "bind" && v.Target == defaults.BackupMount && v.Source != ""
	})
	if i < 0 {
		return
	}
	v := svc.Volumes[i]
	b.WriteString("    volumes:\n")
	fmt.Fprintf(b, "      - type: bind\n        source: %s\n        target: %s\n", quote(v.Source), quote(v.Target))
	if v.ReadOnly {
		b.WriteString("        read_only: true\n")
	}
	b.WriteString("        bind:\n          create_host_path: false\n")
}

func labels(id string, a App) [][2]string {
	l := [][2]string{
		{"traefik.enable", "true"},
		{defaults.TraefikNetworkLabel, a.Network},
		{"traefik.http.routers." + id + ".entrypoints", defaults.EntryPointWeb},
		{"traefik.http.services." + id + ".loadbalancer.server.port", fmt.Sprint(a.Port)},
	}
	switch a.Routing {
	case config.RoutingHost:
		l = append(l, [2]string{"traefik.http.routers." + id + ".rule", "Host(`" + a.Host + "`)"})
	case config.RoutingPath:
		// /<prefix> redirects to /<prefix>/; the prefix is stripped before the
		// request reaches the app and passed on as X-Forwarded-Prefix.
		re := "^(https?://[^/]+" + regexp.QuoteMeta(a.Prefix) + ")$"
		l = append(l,
			// No Host() match: the app answers on whatever name or address reaches the proxy.
			[2]string{"traefik.http.routers." + id + ".rule", "Path(`" + a.Prefix + "`) || PathPrefix(`" + a.Prefix + "/`)"},
			[2]string{"traefik.http.routers." + id + ".middlewares", id + "-slash," + id + "-strip"},
			[2]string{"traefik.http.middlewares." + id + "-slash.redirectregex.regex", dollar(re)},
			[2]string{"traefik.http.middlewares." + id + "-slash.redirectregex.replacement", dollar("${1}/")},
			[2]string{"traefik.http.middlewares." + id + "-strip.stripprefix.prefixes", a.Prefix},
		)
	}
	return l
}

// Managed reports whether hl binds a named volume of the app to data/<app>/<volume>: not
// an external one, nor one with another driver or driver_opts of its own.
func Managed(v compose.Volume) bool {
	return !v.External && (v.Driver == "" || v.Driver == "local") && len(v.DriverOpts) == 0
}

// Routable is nil when the service can be put behind the proxy. One with a
// network_mode (host, service:..., container:..., none) can't join the
// proxy's network: compose refuses network_mode together with networks.
func Routable(m *compose.Model, service string) error {
	if mode := m.Services[service].NetworkMode; mode != "" {
		return fmt.Errorf("service %s uses network_mode: %s, so it can't join the proxy's network", service, mode)
	}
	return nil
}

// Proxy is the compose file for the Traefik container all apps sit behind.
// Traefik's settings are in the static config file it mounts (see Traefik);
// this file only runs the container.
func Proxy(p config.Proxy, f ProxyFiles) string {
	var b strings.Builder
	b.WriteString(header + proxyNote)
	fmt.Fprintf(&b, "name: %s\n\nservices:\n  %s:\n", p.Project, defaults.ProxyService)
	fmt.Fprintf(&b, "    image: %s\n", quote(p.Image))
	fmt.Fprintf(&b, "    restart: %s\n", defaults.ProxyRestart)
	fmt.Fprintf(&b, "    ports:\n      - %s\n", quote(fmt.Sprintf("%s:%d", net.JoinHostPort(p.Bind, fmt.Sprint(p.Port)), defaults.ProxyContainerPort)))
	b.WriteString("    volumes:\n")
	fmt.Fprintf(&b, "      - %s:%s:ro\n", defaults.DockerSocket, defaults.DockerSocket)
	// A $ in the homelab's path is a $, not a variable.
	fmt.Fprintf(&b, "      - %s\n", quote(dollar(f.Static)+":"+defaults.TraefikStaticPath+":ro"))
	b.WriteString("    healthcheck:\n      test: ['CMD', 'traefik', 'healthcheck', '--ping']\n")
	fmt.Fprintf(&b, "      interval: %s\n      timeout: %s\n      retries: %d\n      start_period: %s\n",
		defaults.ProxyHealthInterval, defaults.ProxyHealthTimeout, defaults.ProxyHealthRetries, defaults.ProxyHealthStartPeriod)
	fmt.Fprintf(&b, "    networks: [%s]\n    labels:\n", defaults.ProxyNetworkKey)
	fmt.Fprintf(&b, "      %s: %s\n", defaults.StaticConfigLabel, quote(f.Hash))
	fmt.Fprintf(&b, "\nnetworks:\n  %s:\n    name: %s\n", defaults.ProxyNetworkKey, quote(p.Network))
	if p.Subnet != "" {
		fmt.Fprintf(&b, "    ipam:\n      config:\n        - subnet: %s\n", quote(p.Subnet))
	}
	return b.String()
}

// quote is a YAML single-quoted scalar.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// dollar escapes $ from compose's interpolation.
func dollar(s string) string { return strings.ReplaceAll(s, "$", "$$") }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
