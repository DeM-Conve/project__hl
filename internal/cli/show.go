package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
)

// from formats where a value comes from, dimmed.
func from(source string) string { return dim + source + reset }

func setIn(set bool) string {
	if set {
		return config.FileName
	}
	return "default"
}

func showApp(ctx context.Context, cfg *config.Config, name string, a *config.App) {
	w := table()
	row := func(k, v, src string) {
		if src == "" {
			fmt.Fprintf(w, "  %s\t%s\n", k, v) // worked out by hl, nothing to say where from
			return
		}
		fmt.Fprintf(w, "  %s\t%s  %s\n", k, v, from(src))
	}
	say("%s%s%s", bold, name, reset)
	row("folder", tilde(cfg.AppDir(a)), config.FileName)
	routing := cfg.Routing(a)
	row("project", cfg.ProjectName(name), "")

	// The compose files and, unless pinned, the service and port hl routes to.
	var model *compose.Model
	var modelErr error
	p, err := project(cfg, name, a)
	if err != nil {
		modelErr = err
	} else {
		var files []string
		for _, f := range p.Files {
			if r, err := filepath.Rel(p.Dir, f); err == nil {
				f = r
			}
			files = append(files, f)
		}
		src := "found in the folder"
		if len(a.Compose) > 0 {
			src = config.FileName
		}
		row("compose", strings.Join(files, ", "), src)
		if routing != config.RoutingNone && (a.Service == "" || a.Port == 0) {
			model, modelErr = p.Model(ctx)
		}
	}

	if routing == config.RoutingNone {
		row("routing", routing+" (not behind the proxy)", setIn(a.Routing != ""))
	} else {
		service, serviceFrom := a.Service, config.FileName
		port, portFrom := fmt.Sprint(a.Port), config.FileName
		if a.Service == "" {
			service, serviceFrom = detected(model, func(m *compose.Model) (string, error) { return m.Exposed() })
		}
		if a.Port == 0 {
			port, portFrom = detected(model, func(m *compose.Model) (string, error) {
				s := a.Service
				if s == "" {
					var err error
					if s, err = m.Exposed(); err != nil {
						return "", err
					}
				}
				n, err := m.TargetPort(s)
				return fmt.Sprint(n), err
			})
		}
		row("service", service, serviceFrom)
		row("port", port, portFrom)
		routingFrom := setIn(a.Routing != "")
		if a.Routing == "" {
			routingFrom = "default (proxy.routing)"
		}
		row("routing", routing, routingFrom)
		row("url", cfg.URL(name, a)+"/", "")
		if routing == config.RoutingHost {
			row("host", cfg.Host(name, a), setIn(a.Host != ""))
		}
	}
	keepFrom := "default (keep_backups)"
	if a.KeepBackups != 0 {
		keepFrom = config.FileName
	}
	row("backups", fmt.Sprint(cfg.Keep(a), " kept"), keepFrom)
	row("data", tilde(cfg.DataDir(name)), "")
	if p != nil && len(p.EnvFiles) > 0 {
		src := "the app's own, read by compose"
		if p.EnvFiles[0] == cfg.HomeEnvFile(name) {
			src = "read by compose, instead of the app's own"
		}
		row("env file", tilde(p.EnvFiles[0]), src)
		if names := config.EnvNames(p.EnvFiles[0]); len(names) > 0 {
			row("", strings.Join(names, ", "), "")
		}
	}
	_ = w.Flush()

	say("  env %s(what the app's compose files can use as ${NAME})%s", dim, reset)
	w = table()
	for _, v := range cfg.EnvVars(name, a) {
		src := envSource(name, v.Source)
		if v.Raw != "" && v.Raw != v.Value {
			src += ": " + v.Raw
		}
		if v.Overrides != "" {
			src += ", over the " + envSource(name, v.Overrides)
		}
		fmt.Fprintf(w, "    %s=%s  %s\n", v.Name, v.Value, from(src))
	}
	_ = w.Flush()
	if modelErr != nil {
		say("%snote:%s %v", yellow, reset, modelErr)
	}
}

// envSource names an env value's source for the user.
func envSource(app, source string) string {
	switch source {
	case config.SourceAppEnv:
		return "apps." + app + ".env"
	case config.SourceSharedEnv:
		return "shared env"
	}
	return source
}

// detected is a value hl works out from the app's compose model, and its source.
func detected(m *compose.Model, get func(*compose.Model) (string, error)) (value, source string) {
	if m == nil {
		return "?", "detected when the app starts (its compose config can't be read now)"
	}
	v, err := get(m)
	if err != nil {
		return "?", "can't detect: " + err.Error()
	}
	return v, "detected"
}
