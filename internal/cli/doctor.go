package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
	"github.com/DeM-Conve/project__hl/internal/version"
)

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check docker, the homelab folder and every app (paste the output into bug reports)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return doctor(cmd.Context())
		},
	}
}

type checks struct{ bad, warned int }

func (c *checks) ok(what string) { say("%s✓%s %s", green, reset, what) }

func (c *checks) fail(what, fix string) {
	c.bad++
	say("%s✗%s %s", red, reset, what)
	if fix != "" {
		say("    %s%s%s", dim, fix, reset)
	}
}

// note is worth knowing but neither a problem nor a warning.
func (c *checks) note(what string) { say("%s-%s %s", dim, reset, what) }

func (c *checks) warn(what, fix string) {
	c.warned++
	say("%s!%s %s", yellow, reset, what)
	if fix != "" {
		say("    %s%s%s", dim, fix, reset)
	}
}

func (c *checks) check(err error, what string) bool {
	if err == nil {
		c.ok(what)
		return true
	}
	c.fail(what+": "+firstLine(err.Error()), hintFor(err))
	return false
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func doctor(ctx context.Context) error {
	c := &checks{}
	say("%s", version.Get().Full())
	checkLatest(ctx, c, version.Get().Version)

	// Docker.
	path, err := exec.LookPath("docker")
	if err != nil {
		c.fail("docker is not installed (not on PATH)", "install Docker: https://docs.docker.com/engine/install/")
		return c.result()
	}
	client, _ := docker(ctx, "version", "--format", "{{.Client.Version}}")
	c.ok(fmt.Sprintf("docker %s (%s)", strings.TrimSpace(client), path))
	server, err := docker(ctx, "info", "--format", "{{.ServerVersion}} on {{.OperatingSystem}} ({{.OSType}}/{{.Architecture}})")
	daemon := err == nil
	if daemon {
		c.ok("docker daemon " + strings.TrimSpace(server))
	} else {
		c.check(err, "docker daemon")
	}
	v, err := docker(ctx, "compose", "version", "--short")
	v = strings.TrimSpace(v)
	switch {
	case err != nil:
		c.fail("docker compose plugin is missing", "install the compose plugin: https://docs.docker.com/compose/install/")
	case !composeAtLeast(v, defaults.ComposeMinMajor, defaults.ComposeMinMinor):
		c.fail(fmt.Sprintf("docker compose %s is too old", v), fmt.Sprintf("hl needs v%d.%d or newer - update the compose plugin", defaults.ComposeMinMajor, defaults.ComposeMinMinor))
	default:
		c.ok("docker compose " + v)
	}

	// The homelab.
	home, err := config.Home(homeFlag)
	if err != nil {
		c.fail("no homelab found", "create one with `hl init <folder>`")
		return c.result()
	}
	cfg, err := config.Load(home)
	if err != nil {
		c.fail("homelab "+home, "")
		for _, l := range strings.Split(err.Error(), "\n") {
			say("    %s", l)
		}
		return c.result()
	}
	c.ok(fmt.Sprintf("homelab %s (%s)", cfg.Dir, plural(len(cfg.Apps), "app", "apps")))
	if !c.check(migrateState(ctx, cfg.Dir), "generated files in "+cfg.StateRoot()) {
		return c.result()
	}
	if err := ownState(cfg); err != nil {
		c.check(err, "generated folder")
		return c.result()
	}

	// The proxy.
	p := cfg.Proxy
	if ip := net.ParseIP(p.Bind); ip != nil && !ip.IsLoopback() {
		c.warn(fmt.Sprintf("the proxy listens on %s: apps are reachable from your network, without a password", p.Bind),
			"if that isn't what you want: `hl set proxy bind="+defaults.Bind+"`")
	}
	doctorProxy(cfg, func(ok bool, what, fix string) {
		if ok {
			c.ok(what)
		} else {
			c.fail(what, fix)
		}
	})
	var inv *inventory
	if daemon {
		inv, err = containers(ctx)
		if c.check(err, "listing containers") {
			switch {
			case inv.owner(cfg, cfg.ProxyProject()) != "":
				// Reported by doctorProxy above.
			case inv.running(cfg.ProxyProject()):
				// The same check as hl status proxy: compose's hash of the running container's config.
				if proxyBehind(cfg, runningProxyHash(ctx, cfg)) {
					c.warn("proxy running, but behind "+config.FileName, "apply it: hl up")
				} else {
					c.ok(fmt.Sprintf("proxy running on %s:%d", p.Bind, p.Port))
				}
			default:
				if c.check(checkPort(ctx, cfg), fmt.Sprintf("proxy port %s:%d is free", p.Bind, p.Port)) {
					c.check(checkNetwork(ctx, cfg), "proxy network "+p.Network)
				}
			}
			for _, n := range cfg.Names() {
				if other := inv.owner(cfg, cfg.ProjectName(n)); other != "" {
					c.fail(fmt.Sprintf("app %s: Docker project %s belongs to the homelab in %s", n, cfg.ProjectName(n), other),
						"give this homelab a name of its own ("+nameHowTo+")")
				}
			}
		}
	}

	// The apps: each must resolve (docker compose config) and get its override.
	contracts := map[string]bool{}
	for _, n := range cfg.Names() {
		pa, err := prepare(ctx, cfg, n)
		if c.check(err, "app "+n) {
			_, err := contract(n, pa.Model)
			contracts[n] = !errors.Is(err, errNoContract)
		}
	}
	for _, n := range cfg.Names() {
		if exists(cfg.OldDataDir(n)) && !cfg.HomeTaken(n) {
			c.note(fmt.Sprintf("%s's data is in %s/%s, the old place - to move it to %s/%s: hl down %s, then hl init", n, defaults.DataDir, n, defaults.AppsDir, n, n))
		}
	}
	doctorBackups(c, cfg, inv, contracts)
	return c.result()
}

// doctorBackups fails apps whose backups can't work (a bad folder, a backup service that
// restarts or is unhealthy) and warns about stale backups and backups kept only on this disk,
// as hl status shows them.
func doctorBackups(c *checks, cfg *config.Config, inv *inventory, contracts map[string]bool) {
	now := time.Now()
	var bs []appBackup
	for _, n := range cfg.Names() {
		b := backupOf(cfg, inv, n, cfg.Apps[n], now)
		bs = append(bs, b)
		svc := backupServiceTrouble(inv, cfg.ProjectName(n))
		// Also an app that isn't running and has no archives yet: its compose file says it
		// follows the contract.
		unset := (b.known || contracts[n]) && !cfg.BackupConfigured(n)
		if unset {
			c.warn(fmt.Sprintf("app %s: backups not configured, so hl backup and restore refuse", n), configureHint(dotEnvBackups(cfg), []string{n}))
		}
		switch {
		case b.problem != "":
			c.fail(fmt.Sprintf("app %s: %s", n, b.problem), "then: hl up "+n)
		case svc != "":
			c.fail(fmt.Sprintf("app %s: its %s service is %s, so it takes no backups", n, defaults.BackupService, svc),
				"see why: hl logs "+n+" "+defaults.BackupService)
		case !b.known, unset && (b.age == "none" || b.stale):
		case b.age == "none":
			c.warn(fmt.Sprintf("app %s has no backups yet (in %s)", n, tilde(b.dir)), "make one: hl backup "+n)
		case b.stale:
			c.warn(fmt.Sprintf("app %s: newest backup is %s", n, strings.TrimSuffix(b.age, " !")),
				"make one: hl backup "+n+"; its backup service's log: hl logs "+n+" "+defaults.BackupService)
		default:
			c.ok(fmt.Sprintf("app %s: newest backup %s", n, b.age))
		}
		// Outside the homelab but on the same disk: fine for a synced folder, not for a plain one.
		if b.known && !b.local {
			if same, ok := fsutil.SameDevice(b.dir, cfg.Dir); ok && same {
				c.note(fmt.Sprintf("%s backups are on the same disk as your data - fine only if %s is synced off this machine", n, tilde(b.dir)))
			}
		}
	}
	if len(rotatedFolders(cfg, inv)) > 0 {
		if inv.running(cfg.RotationProject()) {
			c.ok("backup rotation running")
		} else {
			c.warn("backup rotation isn't running: old scheduled backups pile up until the next hl backup", "start it: hl up")
		}
	}
	if onlyLocal(bs) {
		c.warn("backups are only on this disk ("+defaults.AppsDir+"/<app>/"+defaults.BackupsDir+"): losing the machine loses them",
			"keep them on a drive or a synced folder: "+localHint(cfg))
	}
}

// backupServiceTrouble is "restarting" or "unhealthy" when a container of the project's backup
// service (the one with the contract label) is, else "".
func backupServiceTrouble(inv *inventory, project string) string {
	for _, ct := range inv.of(project) {
		if ct.contract == "" || ct.service != defaults.BackupService {
			continue
		}
		switch {
		case ct.state == "restarting":
			return "restarting"
		case health(ct) == "unhealthy":
			return "unhealthy"
		}
	}
	return ""
}

// latestReleaseURL is where checkLatest asks for the latest release; tests replace it.
var latestReleaseURL = defaults.LatestReleaseURL

// checkLatest warns when this hl is older than the latest release. A development build is
// not compared; a `go install` of a commit is told how to install a release. Offline, or when
// GitHub doesn't answer in time, it says nothing: doctor checks this machine, not the network.
func checkLatest(ctx context.Context, c *checks, current string) {
	switch version.Kind(current) {
	case version.KindDev:
		return
	case version.KindPseudo:
		c.warn("hl "+current+" is a build of a commit (go install), not a release",
			"install a release: "+defaults.InstallCommand+"  (or download one from "+defaults.ReleasesPage+")")
		return
	}
	latest := latestRelease(ctx)
	switch {
	case latest == "":
	case version.Newer(latest, current):
		c.warn("hl "+current+" is out of date: "+latest+" is the latest release",
			"update: "+defaults.InstallCommand+"  (what changed: "+defaults.ReleasesPage+")")
	default:
		c.ok("hl " + current + " is the latest release")
	}
}

// latestRelease is the tag of the latest GitHub release, or "" when it can't be had quickly.
func latestRelease(ctx context.Context) string {
	ctx, cancel := context.WithTimeout(ctx, defaults.UpdateCheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	var r struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil || version.Kind(r.Tag) != version.KindRelease {
		return ""
	}
	return r.Tag
}

func (c *checks) result() error {
	fmt.Fprintln(stdout)
	if c.bad > 0 {
		return withHint(errors.New(plural(c.bad, "problem", "problems")+" found"),
			"fix them and run `hl doctor` again; for a bug report, paste this output (check it for private paths first)")
	}
	say("all good%s", map[bool]string{true: " (" + plural(c.warned, "warning", "warnings") + ")", false: ""}[c.warned > 0])
	return nil
}

// composeAtLeast compares a compose version like "2.29.1" or "5.1.4".
func composeAtLeast(v string, major, minor int) bool {
	var ma, mi int
	if _, err := fmt.Sscanf(strings.TrimPrefix(v, "v"), "%d.%d", &ma, &mi); err != nil {
		return false
	}
	return ma > major || (ma == major && mi >= minor)
}
