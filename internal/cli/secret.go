package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// setSecrets is `hl set <app> --secret KEY`: KEY's value, asked for or read from stdin, goes into
// the app's .env in the homelab; `KEY=` removes it. Values are never printed, nor taken from the
// command line, where the shell's history and other users could see them.
func setSecrets(ctx context.Context, in io.Reader, app string, args []string) error {
	usage := func(format string, a ...any) error {
		return &usageError{err: withHint(fmt.Errorf(format, a...), "hl set <app> --secret KEY asks for the value, or reads it from stdin; --secret KEY= removes it"), cmd: "hl set"}
	}
	cfg, err := load()
	if err != nil {
		return err
	}
	if app == config.ProxyScope {
		return usage("secrets are an app's, not the proxy's")
	}
	if _, err := appArg(cfg, app); err != nil {
		return err
	}
	if cfg.HomeTaken(app) {
		return withHint(fmt.Errorf("%s's own folder is in %s, where hl would keep its .env", app, cfg.AppsRoot()),
			"edit its own .env, or move the app's folder elsewhere (hl set %s path=<folder>)", app)
	}
	terminal := stdinTerminal(in)
	asked := 0
	for _, arg := range args {
		key, value, given := strings.Cut(arg, "=")
		if value != "" {
			return usage("--secret takes a name, not its value")
		}
		if err := config.ValidEnvName(key); err != nil {
			return usage("--secret: %v", err)
		}
		if !given {
			asked++
		}
	}
	if asked > 1 && !terminal {
		return usage("one --secret at a time when the value comes from stdin")
	}
	file := cfg.HomeEnvFile(app)
	p := newPrompter(in, stderr)
	warned := cfg.ImportsEnv(app, cfg.Apps[app]) // importEnv warns for the file it copies
	for _, arg := range args {
		key, _, remove := strings.Cut(arg, "=")
		var value *string
		if !remove {
			v, err := readSecret(in, p, key, terminal)
			if err != nil {
				return err
			}
			if v == "" {
				return usage("no value for %s, so nothing changed", key)
			}
			value = &v
		}
		if err := ignoreApps(ctx, cfg); err != nil {
			return err
		}
		if err := importEnv(ctx, stdout, cfg, []string{app}); err != nil {
			return err
		}
		var had bool
		if err := config.Locked(ctx, cfg.Dir, func() (err error) {
			had, err = config.SetEnvFile(file, key, value)
			return err
		}); err != nil {
			return fmt.Errorf("%s: %w", relTo(cfg.Dir, file), err)
		}
		switch {
		case value != nil:
			say("set %s in %s", key, relTo(cfg.Dir, file))
		case had:
			say("removed %s from %s", key, relTo(cfg.Dir, file))
		default:
			say("%s isn't in %s", key, relTo(cfg.Dir, file))
		}
		if value != nil {
			if !warned {
				warnCommitted(ctx, cfg, app)
				warned = true
			}
			for _, v := range cfg.EnvVars(app, cfg.Apps[app]) {
				if v.Name == key {
					warn("hl gives %s a value of its own (%s), which wins over this one", key, envSource(app, v.Source))
				}
			}
		}
	}
	say("apply it: hl up %s", app)
	return nil
}

// readSecret reads one value: typed without showing it, or all of stdin less its last newline.
func readSecret(in io.Reader, p *prompter, key string, terminal bool) (string, error) {
	if !terminal {
		b, err := io.ReadAll(io.LimitReader(in, defaults.MaxSecret+1))
		if err == nil && len(b) > defaults.MaxSecret {
			err = errors.New("the value on stdin is too long")
		}
		return strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r"), err
	}
	fmt.Fprintf(stderr, "%s (not shown): ", key)
	f, ok := in.(*os.File)
	if !ok {
		return p.line(), nil
	}
	b, err := term.ReadPassword(int(f.Fd()))
	fmt.Fprintln(stderr)
	return string(b), err
}
