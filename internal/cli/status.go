package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
)

func statusCmd() *cobra.Command {
	var composeOut, settings bool
	c := &cobra.Command{
		Use:   "status [app|proxy]",
		Short: "Apps, their state, health, newest backup and URLs; with an app or proxy, everything hl knows about it",
		Long: `With no app: the proxy, then every app's state, health, newest backup, URL and folder.

With an app: its folder and compose files, the service and port behind the proxy, routing,
URL and host, the data folder, and every variable hl gives its compose files with where the
value comes from (hl, hl default, the shared env or the app's env). With proxy: its state and
health, where it listens, every proxy setting, and warnings (a running proxy that predates the
config, an old image). --settings: the homelab folder, the proxy's settings that hl.yml sets,
the shared env (with the time zone apps get), where hl init looks for apps, and the apps.

Each value says where it comes from: hl.yml, default, or detected (from the app's compose
config). Change them with hl set. hl status <app> --compose prints the app's whole compose
config as hl runs it: its own files plus hl's override.`,
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeTarget,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := load()
			if err != nil {
				return err
			}
			if len(args) == 0 {
				switch {
				case composeOut:
					return &usageError{err: errors.New("--compose takes an app or proxy: hl status <app> --compose"), cmd: "hl status"}
				case settings:
					return showHomelab(cfg)
				}
				if err := printStatus(cmd.Context(), cfg); err != nil {
					return err
				}
				syncHint(stdout, cfg)
				return nil
			}
			if settings {
				return &usageError{err: errors.New("--settings is the homelab's; with an app or proxy hl status shows its settings already"), cmd: "hl status"}
			}
			if args[0] == proxyArg {
				if composeOut {
					p, err := proxy(cfg)
					if err != nil {
						return err
					}
					return p.Run(cmd.Context(), "config")
				}
				return showProxy(cfg)
			}
			a, err := appArg(cfg, args[0])
			if err != nil {
				return err
			}
			if composeOut {
				p, err := prepared(cmd.Context(), cfg, args[0])
				if err != nil {
					return err
				}
				return p.Run(cmd.Context(), "config")
			}
			showApp(cmd.Context(), cfg, args[0], a)
			return nil
		},
	}
	c.Flags().BoolVar(&composeOut, "compose", false, "with an app or proxy: print the whole compose config as hl runs it (the app's files plus hl's override)")
	c.Flags().BoolVar(&settings, "settings", false, "the homelab's own settings: folder, proxy, shared env, projects folders, apps")
	return c
}

func table() *tabwriter.Writer { return tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0) }

func printStatus(ctx context.Context, cfg *config.Config) error {
	inv, dockerErr := containers(ctx)
	// Without Docker, still show what hl.yml says (states unknown), then fail.
	err := printTable(ctx, cfg, inv)
	if dockerErr != nil {
		return fmt.Errorf("can't ask Docker for the apps' state: %w", dockerErr)
	}
	return err
}

func printTable(ctx context.Context, cfg *config.Config, inv *inventory) error {
	proxyState, note := red+"stopped"+reset, ""
	switch {
	case inv == nil:
		proxyState = "unknown"
	case inv.owner(cfg, cfg.ProxyProject()) != "":
		// Not this homelab's proxy: its address would only mislead.
		say("%sproxy:%s %srun by another homelab (%s) - see hl doctor%s", bold, reset, yellow, inv.owner(cfg, cfg.ProxyProject()), reset)
		say("%shome %s%s", dim, tilde(cfg.Dir), reset)
		proxyState = ""
	case inv.running(cfg.ProxyProject()):
		proxyState = green + "running" + reset
		// The proxy keeps the address it was started with until `hl up` (or `hl up proxy`): show that one,
		// and the app URLs on the port that actually serves them.
		if host, port, ok := publishedAddr(ctx, cfg.ProxyProject()); ok && addrDiffers(cfg, host, port) {
			note = fmt.Sprintf("%s says %s - apply it: hl up", config.FileName,
				net.JoinHostPort(cfg.Proxy.Bind, strconv.Itoa(cfg.Proxy.Port)))
			live := *cfg
			live.Proxy.Bind, live.Proxy.Port = host, port
			cfg = &live
		}
	}
	if proxyState != "" {
		say("%sproxy%s %s  %s%s%s  %shome %s%s", bold, reset, proxyState, dim,
			net.JoinHostPort(cfg.Proxy.Bind, strconv.Itoa(cfg.Proxy.Port)), reset, dim, tilde(cfg.Dir), reset)
	}
	if note != "" {
		say("%snote:%s %s", yellow, reset, note)
	}
	fmt.Fprintln(stdout)
	if len(cfg.Apps) == 0 {
		say("no apps yet - add one with `hl add <folder>`")
		return nil
	}
	w := table()
	fmt.Fprintf(w, "APP\tSTATE\tHEALTH\tBACKUP\tURL\tFOLDER\n")
	now := time.Now()
	var backups []appBackup
	for _, n := range cfg.Names() {
		a := cfg.Apps[n]
		u := cfg.URL(n, a)
		if u != "" {
			u += "/"
		} else {
			u = "-"
		}
		state, health := "?", "?"
		if inv != nil {
			if other := inv.owner(cfg, cfg.ProjectName(n)); other != "" {
				state, health = "other homelab", "-"
			} else {
				state, health = summarize(inv.of(cfg.ProjectName(n)))
			}
		}
		b := backupOf(cfg, inv, n, a, now)
		backups = append(backups, b)
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", n, state, health, b.age, u, tilde(cfg.AppDir(a)))
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if onlyLocal(backups) {
		say("%sbackups are only on this disk: %s%s", yellow, offMachineHint, reset)
	}
	return nil
}

// health is a container's healthcheck state from its docker ps status:
// healthy, unhealthy, starting, or "" without a healthcheck.
func health(c container) string {
	s := c.status
	switch {
	case strings.Contains(s, "(unhealthy)"):
		return "unhealthy"
	case strings.Contains(s, "(health: starting)"):
		return "starting"
	case strings.Contains(s, "(healthy)"):
		return "healthy"
	}
	return ""
}

// summarize is an app's STATE (up n/m, partial n/m, down) and HEALTH
// (healthy, starting, unhealthy: <services>, or - without healthchecks).
// tabwriter counts bytes, so no colour here.
func summarize(cs []container) (state, healthText string) {
	if len(cs) == 0 {
		return "down", "-"
	}
	up := 0
	var bad, starting []string
	checked, healthy := 0, 0
	for _, c := range cs {
		if c.state == "running" {
			up++
		}
		switch h := health(c); {
		case c.state == "restarting":
			bad = append(bad, c.service+" restarting")
		case c.state != "running":
			bad = append(bad, c.service+" "+c.state)
		case h == "unhealthy":
			checked++
			bad = append(bad, c.service)
		case h == "starting":
			checked++
			starting = append(starting, c.service)
		case h == "healthy":
			checked++
			healthy++
		}
	}
	state = fmt.Sprintf("up %d/%d", up, len(cs))
	if up < len(cs) {
		state = fmt.Sprintf("partial %d/%d", up, len(cs))
	}
	sort.Strings(bad)
	sort.Strings(starting)
	switch {
	case len(bad) > 0:
		return state, "unhealthy: " + strings.Join(uniq(bad), ", ")
	case len(starting) > 0:
		return state, "starting: " + strings.Join(uniq(starting), ", ")
	case checked > 0 && healthy == checked:
		return state, "healthy"
	}
	return state, "-"
}

func sortedServices(m map[string]compose.Service) []string {
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
