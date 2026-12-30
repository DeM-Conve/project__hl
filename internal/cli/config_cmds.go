package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// upgradeConfig brings hl.yml to the current format before hl edits it, and says so: an older
// file keeps working as it is, but is never changed silently.
func upgradeConfig(dir string) error {
	from, err := config.Upgrade(dir)
	if err != nil {
		return err
	}
	if from != defaults.ConfigVersion {
		fmt.Fprintf(stderr, "%snote:%s upgraded %s to version %d (only its version: line changed); an older hl refuses it now\n",
			yellow, reset, config.FileName, defaults.ConfigVersion)
	}
	return nil
}

// homeDir is the homelab folder without loading hl.yml, for commands that must work on a
// broken hl.yml (fixing it).
func homeDir() (string, error) { return config.Home(homeFlag) }

const setScopesHelp = `What to change is the first argument:
  <app>    that app's settings. Keys: ` + "%s" + `
  proxy    the proxy (proxy: in hl.yml). Keys: ` + "%s" + `
  (none)   the homelab: the env every app gets (an app's own env wins), name, and where hl init
           looks for apps. Keys: ` + "%s" + `
env takes a name: env.TZ=UTC.`

// setAppKeys are the keys `hl set <app>` takes: the app's settings, and name (a rename).
func setAppKeys() []string {
	keys := append(config.AppKeys(), "name")
	sort.Strings(keys)
	return keys
}

// knownSetting reports whether key (port, env.TZ, ...) is one of scope's settings.
func knownSetting(scope, key string) bool {
	keys := setAppKeys()
	switch scope {
	case config.HomelabScope:
		keys = config.HomelabKeys()
	case config.ProxyScope:
		keys = config.ProxyKeys()
	}
	field, _, _ := strings.Cut(key, ".")
	for _, k := range keys {
		if strings.TrimSuffix(k, ".") == field {
			return true
		}
	}
	return false
}

func scopesHelp() string {
	return fmt.Sprintf(setScopesHelp, strings.Join(setAppKeys(), ", "), strings.Join(config.ProxyKeys(), ", "),
		strings.Join(config.HomelabKeys(), ", "))
}

func setCmd() *cobra.Command {
	var secrets []string
	c := &cobra.Command{
		Use:   "set [<app>|proxy] key=value...",
		Short: "Change or remove settings of an app, the proxy or the homelab (keeps hl.yml's comments; checks the result first)",
		Long: `Change settings in hl.yml without opening it. ` + scopesHelp() + `
key= removes a setting, so its default applies again. Lists are comma-separated; key+=value
adds entries and key-=value removes them. hl.yml keeps its comments and is only written if
the result is valid; hl then says which command applies the change. name renames every
Docker project, so it needs this homelab's apps and proxy stopped.

  hl set my-app routing=host host=my-app.example.com
  hl set my-app port=8080 env.TZ=UTC
  hl set proxy port=8080 bind=0.0.0.0
  hl set env.TZ=Europe/Berlin
  hl set projects+=~/src ignore+='scratch-*'
  hl set my-app routing= env.TZ=     # remove them: the defaults apply
  hl set proxy port=

Passwords and tokens go into the app's .env in the homelab (apps/<app>/.env), never into
hl.yml. hl asks for the value, or reads it from stdin; hl status <app> lists the names.

  hl set my-app --secret DB_PASSWORD
  hl set my-app --secret API_TOKEN < token.txt
  hl set my-app --secret DB_PASSWORD=     # remove it`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeSetKeys(true),
		RunE: func(cmd *cobra.Command, args []string) error {
			scope, kvs := args[0], args[1:]
			if len(secrets) > 0 {
				if len(kvs) > 0 || strings.Contains(scope, "=") {
					return &usageError{err: errors.New("--secret goes with an app's name and nothing else: hl set <app> --secret KEY"), cmd: "hl set"}
				}
				return setSecrets(cmd.Context(), cmd.InOrStdin(), scope, secrets)
			}
			if strings.Contains(scope, "=") {
				// App names have no "=": no app given, the shared settings.
				scope, kvs = config.HomelabScope, args
			} else if len(kvs) == 0 {
				if home, err := homeDir(); err == nil && scope != config.ProxyScope && !config.HasApp(home, scope) {
					if config.IsHomelabKey(scope) {
						// hl set env.TZ, ignore: a homelab setting without its value.
						return &usageError{err: withHint(fmt.Errorf("%s needs a value", scope), "hl set %s=<value>", scope), cmd: cmd.CommandPath()}
					}
					return unknownScope(home, "set", scope, scope+"=<value>")
				}
				return &usageError{err: fmt.Errorf("nothing to set for %q - give key=value, e.g. hl set %s port=8080", scope, scope), cmd: cmd.CommandPath()}
			}
			changes, err := parseSettings(scope, kvs)
			if err != nil {
				return &usageError{err: err, cmd: cmd.CommandPath()}
			}
			if scope == config.HomelabScope {
				home, _ := homeDir()
				for i, c := range changes {
					// key= also removes a key hl.yml has at the top that isn't a setting (to fix it).
					if !config.IsHomelabKey(c.Key) && (!c.Unset || home == "" || !config.Present(home, config.HomelabScope, c.Key)) {
						return notHomelabKey("set", c.Key, kvs[i])
					}
				}
			}
			return editScope(cmd.Context(), scope, changes)
		},
	}
	c.Flags().StringArrayVar(&secrets, "secret", nil, "set a variable of the app's .env in the homelab, asking for its value (KEY= removes it)")
	return c
}

// unknownScope is the usage error for `hl set <x>` or `hl set <x>=` with nothing after it, where
// x is neither an app nor the proxy: a setting of another scope says which (notHomelabKey), any
// word close to an app's name is a mistyped app name, as for every command that takes an app.
func unknownScope(home, verb, scope, arg string) error {
	setting := strings.Contains(scope, ".") || slices.Contains(config.ProxyKeys(), scope) || slices.Contains(setAppKeys(), scope)
	if cfg, err := config.Load(home); err == nil && !setting {
		if _, err := cfg.App(scope); err != nil && strings.Contains(err.Error(), " - did you mean ") {
			return &usageError{err: withHint(err, "%s", appsHint), cmd: "hl " + verb}
		}
	}
	return notHomelabKey(verb, scope, arg)
}

// notHomelabKey is the usage error for a key given without an app that isn't a homelab
// setting: it names the scope that has it (hl set routing=host -> hl set proxy routing=host).
// verb is "set" or "unset"; arg is the argument as given.
func notHomelabKey(verb, key, arg string) error {
	field, _, _ := strings.Cut(key, ".")
	cmd := "hl " + verb
	has := func(keys []string) bool {
		for _, k := range keys {
			if strings.TrimSuffix(k, ".") == field {
				return true
			}
		}
		return false
	}
	switch {
	case has(config.ProxyKeys()):
		return &usageError{err: withHint(fmt.Errorf("%s is a proxy setting", field), "%s proxy %s", cmd, arg), cmd: cmd}
	case has(setAppKeys()):
		return &usageError{err: withHint(fmt.Errorf("%s is an app setting", field), "%s <app> %s", cmd, arg), cmd: cmd}
	}
	return &usageError{err: withHint(fmt.Errorf("no app or homelab setting called %q", field),
		"`hl status` lists the apps; homelab settings: %s; proxy settings: %s proxy <key>", strings.Join(config.HomelabKeys(), ", "), cmd), cmd: cmd}
}

// parseSettings turns key=value, key+=value and key-=value arguments into changes; key= with no
// value removes the setting.
func parseSettings(scope string, kvs []string) ([]config.Change, error) {
	var changes []config.Change
	for _, kv := range kvs {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("%q: use key=value, e.g. port=8080", kv)
		}
		op := ""
		if strings.HasSuffix(k, config.OpAdd) || strings.HasSuffix(k, config.OpRemove) {
			k, op = k[:len(k)-1], k[len(k)-1:]
		}
		if v == "" {
			if op != "" {
				return nil, fmt.Errorf("%q: no value - %s%s takes the entries to %s", kv, k, op, map[string]string{config.OpAdd: "add", config.OpRemove: "remove"}[op])
			}
			changes = append(changes, config.Change{Key: k, Unset: true})
			continue
		}
		changes = append(changes, config.Change{Key: k, Value: v, Op: op})
	}
	return changes, nil
}

// homelabChanges prepares changes to the homelab's own settings: projects folders are checked
// and written like hl init writes them, and name may change only while nothing of this
// homelab runs, since it renames every Docker project and network.
func homelabChanges(ctx context.Context, home string, changes []config.Change) error {
	cfg, _ := config.Load(home) // for the projects already listed; nil when hl.yml doesn't load
	for i, c := range changes {
		switch c.Key {
		case "projects":
			if c.Unset {
				continue
			}
			var out []string
			for _, item := range strings.Split(c.Value, ",") {
				if item = strings.TrimSpace(item); item == "" {
					continue
				}
				abs, err := filepath.Abs(config.ExpandHome(item))
				if err != nil {
					return err
				}
				if c.Op == config.OpRemove {
					// The entry as hl.yml has it, in whichever spelling it was given.
					if cfg != nil {
						for _, e := range cfg.Projects {
							if e == item || cfg.Abs(e) == abs {
								item = e
							}
						}
					}
					out = append(out, item)
					continue
				}
				if st, err := os.Stat(abs); err != nil || !st.IsDir() {
					return withHint(fmt.Errorf("projects: folder %s not found", abs), "pass a folder that exists")
				}
				out = append(out, storedPath(home, abs))
			}
			changes[i].Value = strings.Join(out, ",")
		case "name":
			if err := nothingRuns(ctx, cfg); err != nil {
				return err
			}
		}
	}
	return nil
}

// nothingRuns is an error when one of this homelab's apps or its proxy has containers.
func nothingRuns(ctx context.Context, cfg *config.Config) error {
	if cfg == nil {
		return nil // hl.yml doesn't load: nothing hl could have started from it
	}
	inv, err := containers(ctx)
	if err != nil {
		return withHint(fmt.Errorf("can't tell whether this homelab's apps run, so name is left as it is: %w", err),
			"name renames every Docker project; start Docker, `hl down`, then set it")
	}
	var running []string
	if len(inv.of(cfg.ProxyProject())) > 0 && inv.owner(cfg, cfg.ProxyProject()) == "" {
		running = append(running, proxyArg)
	}
	// An earlier hl's: under the new name hl wouldn't find it any more.
	if pn := cfg.OldRotationProject(); len(inv.of(pn)) > 0 && inv.owner(cfg, pn) == "" {
		running = append(running, "the backup rotation")
	}
	for _, n := range cfg.Names() {
		if pn := cfg.ProjectName(n); len(inv.of(pn)) > 0 && inv.owner(cfg, pn) == "" {
			running = append(running, n)
		}
	}
	if len(running) > 0 {
		return withHint(fmt.Errorf("name renames every Docker project and network, and %s still run under the old names", strings.Join(running, ", ")),
			"stop them first: hl down, then set name, then hl up")
	}
	return nil
}

// editScope applies changes to scope (an app, the proxy or the homelab) and says what
// changed and how to apply it.
func editScope(ctx context.Context, scope string, changes []config.Change) error {
	home, err := homeDir()
	if err != nil {
		return err
	}
	if scope == config.HomelabScope {
		if err := homelabChanges(ctx, home, changes); err != nil {
			return err
		}
	}
	isApp := scope != config.HomelabScope && scope != config.ProxyScope
	if isApp {
		// An app that isn't there: the same usage error as every command that takes an app.
		if cfg, err := config.Load(home); err == nil {
			if _, err := appArg(cfg, scope); err != nil {
				return err
			}
		}
		for _, c := range changes {
			if c.Key != "name" || c.Unset {
				continue
			}
			if len(changes) > 1 || c.Op != "" {
				return &usageError{err: errors.New("name= renames the app: give it on its own, e.g. hl set " + scope + " name=<new name>"), cmd: "hl set"}
			}
			if err := renameApp(ctx, home, scope, c.Value); err != nil {
				return err
			}
			if err := upgradeConfig(home); err != nil {
				return err
			}
			say("apply it: hl up %s", c.Value)
			return nil
		}
	}
	if isApp {
		for i, c := range changes {
			if c.Key == "path" && !c.Unset && c.Value != "" {
				// Like hl add: relative to the current folder, written like hl init writes folders.
				abs, err := filepath.Abs(config.ExpandHome(c.Value))
				if err != nil {
					return err
				}
				changes[i].Value = storedPath(home, abs)
			}
		}
	}
	edits := changes
	if isApp {
		// compose+= on an app that names no compose file starts from the one compose picks.
		if cfg, err := config.Load(home); err == nil {
			if a, ok := cfg.Apps[scope]; ok {
				if edits, err = seedCompose(cfg.AppDir(a), a.Compose, changes); err != nil {
					return err
				}
				if err := checkAppChanges(ctx, cfg, scope, a, edits); err != nil {
					return err
				}
			}
		}
	}
	if err := config.Edit(home, scope, edits); err != nil {
		var ve *config.ValueError
		if errors.As(err, &ve) {
			// A value the user gave: say which key and what to do, not where in hl.yml.
			if h := ve.Hint(); h != "" {
				err = withHint(ve, "%s", h)
			}
			return &usageError{err: err, cmd: "hl set"}
		}
		err = withHint(err, "`hl status` lists the apps; `hl set --help` lists the keys")
		var u *config.UnknownError
		if errors.As(err, &u) {
			return &usageError{err: err, cmd: "hl set"}
		}
		return err
	}
	if err := upgradeConfig(home); err != nil {
		return err
	}
	prefix := ""
	switch scope {
	case config.HomelabScope:
	case config.ProxyScope:
		prefix = "proxy."
	default:
		prefix = "apps." + scope + "."
	}
	for _, c := range changes {
		if c.Unset {
			say("unset %s%s", prefix, c.Key)
			if !knownSetting(scope, c.Key) {
				say("note: %s%s was not a known setting; removed it from %s", prefix, c.Key, config.FileName)
			}
		} else {
			say("set %s%s %s= %s", prefix, c.Key, c.Op, c.Value)
		}
	}
	if apply := applyCommand(scope, changes); apply != "" {
		say("apply it: %s", apply)
	}
	if scope == config.HomelabScope {
		overriddenBackupLocation(home, changes)
	}
	return nil
}

// overriddenBackupLocation names the apps whose own BACKUP_LOCATION wins over a homelab-wide
// one just set, with the command that drops each.
func overriddenBackupLocation(home string, changes []config.Change) {
	for _, c := range changes {
		if c.Key != "env."+defaults.BackupLocationVar || c.Unset {
			continue
		}
		cfg, err := config.Load(home)
		if err != nil {
			return
		}
		if apps := ownBackupLocation(cfg); len(apps) > 0 {
			say("%snote:%s these apps set their own %s, which wins over this one; to use this one:", yellow, reset, defaults.BackupLocationVar)
			for _, a := range apps {
				say("  %s", unsetOwnBackupLocation(a))
			}
		}
		warnDotEnvOverridden(cfg)
		return
	}
}

// warnDotEnvOverridden names the apps whose .env sets a BACKUP_LOCATION that the homelab-wide
// value now overrides, with the command that keeps each.
func warnDotEnvOverridden(cfg *config.Config) {
	var keep []string
	for _, n := range cfg.Names() {
		a := cfg.Apps[n]
		if ownsEnv(a, defaults.BackupLocationVar) {
			continue
		}
		v, _ := config.EnvFileValue(cfg.EnvFile(n, a), defaults.BackupLocationVar)
		if v != "" {
			keep = append(keep, "hl set "+n+" 'env."+defaults.BackupLocationVar+"="+v+"'")
		}
	}
	if len(keep) == 0 {
		return
	}
	say("%snote:%s this overrides the %s these apps set in their own %s; to keep theirs:", yellow, reset, defaults.BackupLocationVar, defaults.AppEnvFile)
	for _, c := range keep {
		say("  %s", c)
	}
}

// checkAppChanges refuses an app's path, compose or service change that can't work: the folder
// must exist and have the compose files, and a service must be one of its compose files' (when
// the compose config can be read; without Docker that check is left to hl up).
func checkAppChanges(ctx context.Context, cfg *config.Config, name string, a *config.App, changes []config.Change) error {
	files, svc := false, false
	for _, c := range changes {
		switch c.Key {
		case "path", "compose":
			files = true
		case "service":
			svc = !c.Unset
		}
	}
	if !files && !svc {
		return nil
	}
	b := *a
	b.Env = maps.Clone(a.Env) // decoding reuses a map
	if config.ApplyApp(&b, changes) != nil || b.Path == "" {
		return nil // config.Edit says what is wrong
	}
	p, err := project(cfg, name, &b)
	if err != nil {
		if files {
			return err
		}
		return nil
	}
	if svc && b.Service != "" {
		m, err := p.Model(ctx)
		if err != nil {
			return nil
		}
		if _, ok := m.Services[b.Service]; !ok {
			return withHint(fmt.Errorf("%s: no service %q in its compose files", name, b.Service),
				"services: %s", strings.Join(sortedServices(m.Services), ", "))
		}
	}
	return nil
}

// renameApp is `hl set <old> name=<new>`: the app keeps its settings (and hl.yml its comments),
// its data folder and generated files move along. Refused while the app has containers, since
// they belong to the Docker project of the old name.
func renameApp(ctx context.Context, home, old, new string) error {
	cfg, err := config.Load(home)
	if err != nil {
		return err
	}
	if _, err := appArg(cfg, old); err != nil {
		return err
	}
	if new == old {
		say("%s is already called %s", old, new)
		return nil
	}
	if err := config.ValidName(new); err != nil {
		return withHint(err, "pick another: hl set %s name=<name>", old)
	}
	if _, ok := cfg.Apps[new]; ok {
		return withHint(fmt.Errorf("app %q exists already", new), "pick another name, or `hl remove %s` first", new)
	}
	inv, err := containers(ctx)
	if err != nil {
		return withHint(fmt.Errorf("can't tell whether %s runs, so it keeps its name: %w", old, err),
			"start Docker; renaming needs the app stopped (`hl down %s`)", old)
	}
	if len(inv.of(cfg.ProjectName(old))) > 0 {
		return withHint(fmt.Errorf("%s has containers (Docker project %s); renaming it would leave them behind", old, cfg.ProjectName(old)),
			"stop it first: hl down %s, then hl set %s name=%s, then hl up %s", old, old, new, new)
	}
	if pn := cfg.ProjectName(new); len(inv.of(pn)) > 0 {
		return withHint(fmt.Errorf("%s would use Docker project %s, which exists already", new, pn),
			"pick another name, or remove that project (`docker compose -p %s down`)", pn)
	}
	// Its folder in apps/, and in the old layout its data folder.
	type move struct{ from, to string }
	var moves []move
	oldState := cfg.OldLayout(old) && !cfg.HomeTaken(old)
	if !cfg.HomeTaken(old) {
		moves = append(moves, move{cfg.AppHome(old), cfg.AppHome(new)})
	}
	if cfg.OldLayout(old) {
		moves = append(moves, move{cfg.OldDataDir(old), cfg.OldDataDir(new)})
	}
	for _, to := range []string{cfg.AppHome(new), cfg.OldDataDir(new)} {
		if exists(to) {
			return withHint(fmt.Errorf("%s exists already, and %s's data would move there", to, old),
				"move or remove that folder, or pick another name")
		}
	}
	// The .gitignore may name each app: the new name needs its rules before the data moves.
	cfg.Apps[new] = cfg.Apps[old]
	if err := ignoreApps(ctx, cfg); err != nil {
		return err
	}
	// hl.yml first: it is checked (a clash with another app's host or project) and
	// nothing has moved if it is refused.
	if err := config.RenameApp(home, old, new); err != nil {
		return withHint(err, "pick another name: hl set %s name=<name>", old)
	}
	say("renamed apps.%s to apps.%s", old, new)
	for i, m := range moves {
		if !exists(m.from) {
			continue
		}
		if err := os.Rename(m.from, m.to); err != nil {
			err = fmt.Errorf("moving %s to %s: %w", m.from, m.to, err)
			for _, done := range moves[:i] {
				if exists(done.to) {
					err = errors.Join(err, os.Rename(done.to, done.from))
				}
			}
			if rerr := config.RenameApp(home, new, old); rerr != nil {
				return fmt.Errorf("%w (and hl.yml couldn't be put back: %v)", err, rerr)
			}
			return fmt.Errorf("%w - hl.yml is unchanged", err)
		}
		say("moved its data to %s", m.to)
	}
	// Generated files and the build record: disposable, but moving them saves a rebuild.
	if from, to := cfg.OldStateDir(old), cfg.OldStateDir(new); oldState && config.ForeignState(cfg.Dir) == nil && exists(from) {
		_ = os.RemoveAll(to)
		if err := os.Rename(from, to); err != nil {
			warn("%s stays where it is: %v", from, err)
		}
	}
	return nil
}

// applyCommand is what makes changes to scope take effect; "" when they already have.
func applyCommand(scope string, changes []config.Change) string {
	// hl backup reads these two itself.
	keep, others := false, false
	for _, c := range changes {
		keep = keep || c.Key == "keep_backups"
		others = others || c.Key != "keep_backups" && c.Key != "push_backups"
	}
	switch {
	case !others && keep:
		return "hl backup (it deletes the older ones)"
	case !others:
		return ""
	}
	switch scope {
	case config.HomelabScope:
		scanned, env := false, false
		for _, c := range changes {
			switch k, _, _ := strings.Cut(c.Key, "."); k {
			case "name":
				return "hl up (the apps and the proxy start under the new names)"
			case "keep_backups", "push_backups":
			case "env":
				env = true
			default:
				scanned = true
			}
		}
		switch {
		case scanned && env:
			return "hl init for the projects settings, hl up for the others"
		case scanned:
			return "hl init (adds and removes apps to match)"
		}
		return "hl up (compose recreates the apps whose settings changed)"
	case config.ProxyScope:
		apps := false
		for _, c := range changes {
			switch c.Key {
			case "subnet":
				// Every app joins the proxy's network: both move together.
				return "hl down, then hl up (the proxy network is recreated with the new subnet, and every app joins it again)"
			case "domain", "routing", "port":
				// The apps' routes or their HL_URL (which has the port unless it is 80) change too.
				apps = true
			}
		}
		if apps {
			// A bare hl up applies the proxy's settings, then the apps'.
			return "hl up (the proxy, then the apps, whose routes or URLs change too)"
		}
		return "hl up proxy"
	}
	return "hl up " + scope
}

// completeSetKeys completes the first argument (an app, proxy, or a shared key), then that
// scope's setting keys (with "=" when setting).
func completeSetKeys(setting bool) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	keys := func(list []string) []string {
		out := make([]string, 0, len(list))
		for _, k := range list {
			if setting && !strings.HasSuffix(k, ".") {
				k += "="
			}
			out = append(out, k)
		}
		return out
	}
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		const dir = cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace
		if len(args) == 0 {
			apps, _ := completeApps(cmd, args, toComplete)
			// A trailing space after a scope, none after a shared key being typed.
			if strings.HasPrefix(toComplete, "env.") {
				return keys(config.HomelabKeys()), dir
			}
			return append(append(apps, config.ProxyScope), keys(config.HomelabKeys())...), cobra.ShellCompDirectiveNoFileComp
		}
		switch {
		case strings.Contains(args[0], "=") || config.IsHomelabKey(args[0]) && !setting:
			return keys(config.HomelabKeys()), dir
		case args[0] == config.ProxyScope:
			return keys(config.ProxyKeys()), dir
		}
		return keys(setAppKeys()), dir
	}
}
