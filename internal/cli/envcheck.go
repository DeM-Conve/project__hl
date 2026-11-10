package cli

import (
	"context"
	"fmt"
	"sort"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
)

// unusedEnv are the names in the app's own env that neither its compose files
// nor its environment values refer to. hl passes env to compose only to
// interpolate the files, so those have no effect. nil when it can't tell
// (no Docker, a broken compose file). The shared env is meant for every app
// and isn't checked.
func unusedEnv(ctx context.Context, cfg *config.Config, name string) []string {
	a := cfg.Apps[name]
	if a == nil || len(a.Env) == 0 {
		return nil
	}
	p, err := project(cfg, name, a)
	if err != nil {
		return nil
	}
	used, err := p.Variables(ctx)
	if err != nil {
		return nil
	}
	for _, v := range a.Environment {
		compose.Refs(v, used)
	}
	var out []string
	for k := range a.Env {
		if !used[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// unusedEnvText says that apps.<app>.env.<key> has no effect, and what to do instead.
func unusedEnvText(app, key string) (what, fix string) {
	return fmt.Sprintf("apps.%s.env.%s: no compose file of %s uses ${%s}, so it has no effect", app, key, app, key),
		fmt.Sprintf("env only fills in the app's compose files; to set it in the container use `hl set %s environment.%s=<value>` (and `hl unset %s env.%s`)", app, key, app, key)
}

// warnUnusedEnv warns about the app's env names in keys that have no effect.
func warnUnusedEnv(ctx context.Context, cfg *config.Config, app string, keys map[string]bool) {
	for _, k := range unusedEnv(ctx, cfg, app) {
		if keys == nil || keys[k] {
			what, fix := unusedEnvText(app, k)
			warn("%s\n%shint:%s %s", what, yellow, reset, fix)
		}
	}
}
