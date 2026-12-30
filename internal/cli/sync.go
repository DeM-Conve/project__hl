package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/scan"
)

// modelFunc resolves an app's compose model the way hl add does.
func modelFunc(cfg *config.Config) scan.ModelFunc {
	return func(name string, a *config.App) (*compose.Model, error) {
		p, err := project(cfg, name, a)
		if err != nil {
			return nil, err
		}
		return p.Model(context.Background())
	}
}

// varsFunc lists an app's compose variables, for the env hl maps.
func varsFunc(cfg *config.Config) scan.VarsFunc {
	return func(name string, a *config.App) ([]string, error) {
		p, err := project(cfg, name, a)
		if err != nil {
			return nil, err
		}
		return p.Variables(context.Background())
	}
}

// mapsBasePath reports whether env feeds ${HL_PREFIX} to some variable.
func mapsBasePath(env map[string]string) bool {
	for _, v := range env {
		if strings.Contains(v, "HL_PREFIX") {
			return true
		}
	}
	return false
}

// printEnv lists the env hl mapped for an app, one variable a line.
func printEnv(w io.Writer, indent string, env map[string]string) {
	for _, kv := range scan.EnvList(env) {
		fmt.Fprintf(w, "%senv %s\n", indent, kv)
	}
}

func printPlan(out io.Writer, cfg *config.Config, plan []scan.Action) {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	for _, a := range plan {
		switch a.Kind {
		case scan.Add:
			fmt.Fprintf(w, "  + add\t%s\t%s\t%s\n", a.Name, shortPath(cfg, a.Path), pinned(a.Service, a.Port))
			for _, kv := range scan.EnvList(a.Env) {
				fmt.Fprintf(w, "\t\t\tenv %s\n", kv)
			}
			if a.Note != "" {
				fmt.Fprintf(w, "\t\t\tnote: %s\n", a.Note)
			}
		case scan.Move:
			fmt.Fprintf(w, "  ~ moved\t%s\t%s -> %s\tsame service and port; keeps its settings and %s\n", a.Name, shortPath(cfg, a.Old), shortPath(cfg, a.Path),
				relTo(cfg.Dir, leftOf(cfg, a.Name)))
		case scan.Remove:
			fmt.Fprintf(w, "  - remove\t%s\t%s\tfolder gone; %s stays\n", a.Name, shortPath(cfg, a.Path), relTo(cfg.Dir, leftOf(cfg, a.Name)))
		case scan.Update:
			fmt.Fprintf(w, "  ~ update\t%s\t%s\t%s -> %s\n", a.Name, shortPath(cfg, a.Path), a.Old, pinned(a.Service, a.Port))
		case scan.Skip:
			fmt.Fprintf(w, "  ! skip\t%s\t%s\t%s\n", a.Name, shortPath(cfg, a.Path), a.Reason)
		}
	}
	_ = w.Flush()
}

// shortPath is an app folder as the plan shows it: as in hl.yml, except that under a projects
// folder written as an absolute path it is <projects folder name>/<rest> (code/blog), so a
// long path isn't repeated on every line.
func shortPath(cfg *config.Config, path string) string {
	if !filepath.IsAbs(path) {
		return path
	}
	for _, p := range cfg.Projects {
		if !filepath.IsAbs(p) {
			continue
		}
		if rel, err := filepath.Rel(p, path); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.Join(filepath.Base(p), rel)
		}
	}
	return path
}

func pinned(service string, port int) string {
	if service == "" {
		return "not behind the proxy"
	}
	return fmt.Sprintf("%s:%d", service, port)
}

// applyPlan writes the plan into hl.yml. A removed app is stopped first if
// it still runs; its data folder is never touched.
func applyPlan(out io.Writer, cfg *config.Config, plan []scan.Action) error {
	var added, noBase, moved []string
	for _, a := range plan {
		switch a.Kind {
		case scan.Move:
			if err := config.EditApp(cfg.Dir, a.Name, []config.Change{{Key: "path", Value: a.Path}}); err != nil {
				return err
			}
			moved = append(moved, a.Name)
			fmt.Fprintf(out, "moved %s to %s\n", a.Name, a.Path)
		case scan.Add:
			if err := config.AddApp(cfg.Dir, a.Name, &config.App{Path: a.Path, Service: a.Service, Port: a.Port, Env: a.Env}); err != nil {
				return err
			}
			added = append(added, a.Name)
			if !mapsBasePath(a.Env) {
				noBase = append(noBase, a.Name)
			}
			fmt.Fprintf(out, "added %s\n", a.Name) // its env was in the plan
			cfg.Apps[a.Name] = &config.App{Path: a.Path}
		case scan.Remove:
			name := cfg.ProjectName(a.Name)
			if inv, err := containers(context.Background()); err == nil && inv.owner(cfg, name) == "" && len(inv.of(name)) > 0 {
				// The folder is gone, so stop it by project name alone.
				if err := downByName(context.Background(), name); err != nil {
					fmt.Fprintf(out, "%swarning:%s couldn't stop %s: %v\n", yellow, reset, a.Name, err)
				}
			}
			if err := config.RemoveApp(cfg.Dir, a.Name); err != nil {
				return err
			}
			removeState(cfg, a.Name)
			fmt.Fprintf(out, "removed %s; its data stays in %s\n", a.Name, relTo(cfg.Dir, leftOf(cfg, a.Name)))
		case scan.Update:
			if err := config.PinApp(cfg.Dir, a.Name, a.Service, a.Port); err != nil {
				return err
			}
			fmt.Fprintf(out, "updated %s: %s\n", a.Name, pinned(a.Service, a.Port))
		}
	}
	if len(added) > 0 {
		if len(noBase) > 0 && cfg.Proxy.Routing == config.RoutingPath {
			// One line, as hl add says it.
			fmt.Fprintf(out, "%shint:%s if links break under /<app>/ (%s): hl set <app> env.<BASE_PATH_VAR>='${HL_PREFIX}' (or routing=host)\n",
				yellow, reset, strings.Join(noBase, ", "))
		}
		fmt.Fprintf(out, "start them: hl up %s\n", strings.Join(added, " "))
	}
	if len(moved) > 0 {
		fmt.Fprintf(out, "apply it: hl up %s (from the new folder)\n", strings.Join(moved, " "))
	}
	return nil
}

// syncHint tells `hl status` readers when hl init has something to do in the projects folders:
// new folders it would add (each new folder's compose model is read, as init does, so one init
// skips - not a web app, a compose error - isn't counted and the hint doesn't stay forever) and
// apps whose folder is gone. Skipped folders aren't mentioned; hl init lists them with the reason.
func syncHint(out io.Writer, cfg *config.Config) {
	if len(cfg.Projects) == 0 {
		return
	}
	d, err := scan.Compare(cfg)
	if err != nil || d.Changes() == 0 {
		return
	}
	adds := 0
	if len(d.New) > 0 {
		for _, a := range scan.PlanAdds(cfg, d, modelFunc(cfg), nil) {
			if a.Kind == scan.Add {
				adds++
			}
		}
	}
	var parts []string
	if adds > 0 {
		parts = append(parts, plural(adds, "new app", "new apps")+" in "+strings.Join(cfg.Projects, ", "))
	}
	if n := len(d.Gone); n > 0 {
		parts = append(parts, plural(n, "app's folder is", "apps' folders are")+" gone")
	}
	if len(parts) == 0 {
		return
	}
	fmt.Fprintf(out, "\n%s%s - run hl init%s\n", yellow, strings.Join(parts, ", "), reset)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
