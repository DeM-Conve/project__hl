// Package config reads and writes hl.yml, the one file that describes a
// homelab: the proxy and the apps behind it.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

// FileName is the config file at the root of a homelab folder.
const FileName = defaults.ConfigFile

// Routing modes: an app is reached at <domain>/<app>/, at <app>.<domain>, or
// not through the proxy at all.
const (
	RoutingPath = "path"
	RoutingHost = "host"
	RoutingNone = "none"
)

type Config struct {
	// Name sets this homelab apart from others on the same Docker: its compose
	// projects become hl-<name>-<app> and its default network hl-<name>-proxy.
	// Empty for the only (or first) homelab.
	Name string `yaml:"name,omitempty"`
	// The hl.yml format; 0 (no version line) is the format before versions.
	Version int   `yaml:"version,omitempty"`
	Proxy   Proxy `yaml:"proxy"`
	// Settings passed to every app (e.g. TZ); an app's own env wins.
	Env  map[string]string `yaml:"env,omitempty"`
	Apps map[string]*App   `yaml:"apps"`
	// Backup archives hl keeps per app; an app's own value wins.
	KeepBackups int `yaml:"keep_backups,omitempty"`

	// --- projects folders for `hl init` (see projects.go) ---
	// Folders whose subfolders with a compose file are apps.
	Projects []string `yaml:"projects,omitempty"`
	// Folder-name patterns sync skips, on top of defaults.DefaultIgnore.
	Ignore []string `yaml:"ignore,omitempty"`
	// Folder-name prefixes left out of app names: project__blog becomes app blog.
	StripPrefix []string `yaml:"strip_prefix,omitempty"`
	// --- end projects ---

	// Commit and push new backups after hl backup; nil is the default. See PushesBackups.
	PushBackups *bool `yaml:"push_backups,omitempty"`

	// Dir is the homelab folder hl.yml was read from.
	Dir string `yaml:"-"`
}

type Proxy struct {
	// Address and host port the proxy listens on. 127.0.0.1 = this machine only.
	Bind string `yaml:"bind,omitempty"`
	Port int    `yaml:"port,omitempty"`
	// Path routing serves apps at <domain>/<app>/, host routing at <app>.<domain>.
	Domain string `yaml:"domain,omitempty"`
	// Default routing for apps that don't set their own: path or host.
	Routing string `yaml:"routing,omitempty"`
	// Optional fixed subnet for the proxy network, so apps can trust the proxy by address.
	Subnet string `yaml:"subnet,omitempty"`
	Image  string `yaml:"image,omitempty"`
	// Network (shared by the proxy and the exposed app services) and Project (the proxy's
	// compose project) are not settings: both are hl-proxy, or hl-<name>-proxy with the
	// homelab's name. Load fills them in.
	Network string `yaml:"-"`
	Project string `yaml:"-"`
	// Debug turns on Traefik's INFO log and its access log, on the proxy's output (hl logs proxy).
	Debug bool `yaml:"debug,omitempty"`
}

type App struct {
	// The app's folder (its own compose project): absolute, or relative to the homelab folder.
	Path string `yaml:"path"`
	// Compose files inside Path. Default: the one `docker compose` would pick.
	Compose []string `yaml:"compose,omitempty"`
	// The service the proxy forwards to, and its port inside the container.
	Service string `yaml:"service,omitempty"`
	Port    int    `yaml:"port,omitempty"`
	// path, host or none. Default: proxy.routing.
	Routing string `yaml:"routing,omitempty"`
	// Host routing: the host name. Default: <app>.<domain>.
	Host string `yaml:"host,omitempty"`
	// Backup archives hl keeps of this app. Default: the homelab's keep_backups.
	KeepBackups int `yaml:"keep_backups,omitempty"`
	// Settings passed to the app's compose file. Values may use ${HL_URL},
	// ${HL_PREFIX}, ${HL_HOST}, ${HL_DATA} and ${HL_APP}.
	Env map[string]string `yaml:"env,omitempty"`
}

// ValidName reports whether name can be used as an app name.
func ValidName(name string) error {
	if !nameRE.MatchString(name) {
		return fmt.Errorf("app name %q: use lowercase letters, digits, '.', '_' and '-', starting with a letter or digit", name)
	}
	if why, ok := IsReserved(name); ok {
		return fmt.Errorf("app name %q is reserved: %s - choose another name", name, why)
	}
	return nil
}

// NameFor turns a folder name into an app name: "My App" -> "my-app".
func NameFor(folder string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(folder) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			if b.Len() == 0 && (r == '.' || r == '_' || r == '-') {
				continue
			}
			if dash {
				b.WriteByte('-')
				dash = false
			}
			b.WriteRune(r)
		default:
			dash = b.Len() > 0
		}
	}
	return b.String()
}

// Stripped is folder without the first of prefixes it starts with (strip_prefix), unless
// nothing would be left.
func Stripped(folder string, prefixes []string) string {
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(folder, p); ok && p != "" && rest != "" {
			return rest
		}
	}
	return folder
}

// ID is name as Docker and Traefik accept it: my-app.io -> my-app-io.
func ID(name string) string {
	return strings.NewReplacer(".", "-", "_", "-").Replace(name)
}

// ProjectName is the compose project an app runs as in a homelab without a name.
func ProjectName(name string) string { return defaults.Prefix + ID(name) }

// ProjectName is the compose project the app runs as: hl-<app>, or
// hl-<name>-<app> in a named homelab.
func (c *Config) ProjectName(app string) string { return c.projectPrefix() + ID(app) }

// ProxyProject is the proxy's compose project: hl-proxy, or hl-<name>-proxy in a named homelab.
func (c *Config) ProxyProject() string { return c.Proxy.Project }

// RotationProject is the backup rotation container's compose project: hl_backup-rotation, or
// hl-<name>_backup-rotation in a named homelab.
func (c *Config) RotationProject() string {
	return strings.TrimSuffix(c.projectPrefix(), "-") + defaults.RotationSuffix
}

func (c *Config) projectPrefix() string {
	if c.Name == "" {
		return defaults.Prefix
	}
	return defaults.Prefix + c.Name + "-"
}

// Load reads <dir>/hl.yml, checks it strictly and fills in defaults.
func Load(dir string) (*Config, error) {
	path := filepath.Join(dir, FileName)
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &NotFoundError{Dir: dir}
	}
	if err != nil {
		return nil, err
	}
	if err := problemsErr(path, check(b, dir)); err != nil {
		return nil, err
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.Dir = dir
	c.defaults()
	return &c, nil
}

func (c *Config) defaults() {
	p := &c.Proxy
	if p.Bind == "" {
		p.Bind = defaults.Bind
	}
	if p.Port == 0 {
		p.Port = defaults.Port
	}
	if p.Domain == "" {
		p.Domain = defaults.Domain
	}
	if p.Routing == "" {
		p.Routing = defaults.Routing
	}
	p.Network, p.Project = defaults.DefaultProxyNetwork, defaults.DefaultProxyProject
	if c.Name != "" {
		p.Network = defaults.Prefix + c.Name + "-" + defaults.NetworkSuffix
		p.Project = defaults.Prefix + c.Name + "-" + defaults.ProxyProjectSuffix
	}
	if p.Image == "" {
		p.Image = defaults.DefaultProxyImage
	}
	if c.KeepBackups == 0 {
		c.KeepBackups = defaults.KeepBackups
	}
	if c.Apps == nil {
		c.Apps = map[string]*App{}
	}
}

// Names returns the app names, sorted.
func (c *Config) Names() []string {
	names := make([]string, 0, len(c.Apps))
	for n := range c.Apps {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// App returns the named app, or an error that suggests a close name.
func (c *Config) App(name string) (*App, error) {
	if a, ok := c.Apps[name]; ok {
		return a, nil
	}
	if len(c.Apps) == 0 {
		return nil, fmt.Errorf("no app %q - this homelab has no apps yet; add one with `hl add <folder>`", name)
	}
	if s := suggest(name, c.Names()); s != "" {
		return nil, fmt.Errorf("no app %q - did you mean %q?", name, s)
	}
	return nil, fmt.Errorf("no app %q (apps: %s)", name, strings.Join(c.Names(), ", "))
}

// AppDir is the app's folder as an absolute path.
func (c *Config) AppDir(a *App) string {
	p := expandHome(a.Path)
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(c.Dir, p)
}

// Routing is how the app is reached: its own setting, else the proxy's default.
func (c *Config) Routing(a *App) string {
	if a.Routing != "" {
		return a.Routing
	}
	return c.Proxy.Routing
}

// Prefix is the app's URL prefix under path routing, /<app>; "" otherwise. Only the app's
// name changes it (`hl set <app> name=<new>`).
func (c *Config) Prefix(name string, a *App) string {
	if c.Routing(a) != RoutingPath {
		return ""
	}
	return "/" + name
}

// Host is the host name the app is reached at.
func (c *Config) Host(name string, a *App) string {
	if c.Routing(a) == RoutingHost {
		if a.Host != "" {
			return a.Host
		}
		return name + "." + c.Proxy.Domain
	}
	return c.pathHost()
}

// pathHost is the host in path-routed URLs: proxy.domain, except that the default domain
// (localhost) can't reach a proxy bound to one other address (127.0.0.2, a LAN IP), so the
// URL names that address instead. Path routes match any host, so it works as it is.
func (c *Config) pathHost() string {
	ip := net.ParseIP(c.Proxy.Bind)
	if c.Proxy.Domain != defaults.Domain || ip == nil || ip.IsUnspecified() ||
		ip.Equal(net.IPv4(127, 0, 0, 1)) || ip.Equal(net.IPv6loopback) {
		return c.Proxy.Domain
	}
	return ip.String()
}

// URL is where the app is opened in a browser, without a trailing slash;
// "" when it isn't behind the proxy.
func (c *Config) URL(name string, a *App) string {
	if c.Routing(a) == RoutingNone {
		return ""
	}
	return "http://" + c.hostPort(c.Host(name, a)) + c.Prefix(name, a)
}

func (c *Config) hostPort(host string) string {
	if c.Proxy.Port != 80 {
		return net.JoinHostPort(host, strconv.Itoa(c.Proxy.Port))
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// File is the homelab's hl.yml.
func (c *Config) File() string { return filepath.Join(c.Dir, FileName) }

// StateRoot holds what hl generates for the proxy and the backup rotation, and the lock file.
func (c *Config) StateRoot() string { return filepath.Join(c.Dir, defaults.StateDir) }

// OverrideFile is the app's generated override.
func (c *Config) OverrideFile(name string) string {
	return filepath.Join(c.StateDir(name), defaults.OverrideFile)
}

// ProxyDir holds the proxy's generated compose file.
func (c *Config) ProxyDir() string { return filepath.Join(c.StateRoot(), defaults.ProxyStateDir) }

// ProxyFile is the proxy's generated compose file.
func (c *Config) ProxyFile() string { return filepath.Join(c.ProxyDir(), defaults.ProxyComposeFile) }

// RotationDir holds the backup rotation container's generated files.
func (c *Config) RotationDir() string { return filepath.Join(c.StateRoot(), defaults.RotationStateDir) }

// PushesBackups reports whether hl backup commits and pushes the archives (push_backups).
func (c *Config) PushesBackups() bool {
	if c.PushBackups != nil {
		return *c.PushBackups
	}
	return defaults.PushBackups
}

// Keep is how many backup archives hl keeps of the app.
func (c *Config) Keep(a *App) int {
	if a.KeepBackups != 0 {
		return a.KeepBackups
	}
	return c.KeepBackups
}

// hlVars are the values an app's settings can refer to, in a fixed order.
var hlVars = []string{"HL_APP", "HL_URL", "HL_PREFIX", "HL_HOST", defaults.DataVar, defaults.BackupsVar}

// Where an app's env value comes from (EnvVar.Source).
const (
	SourceHL        = "hl"
	SourceSharedEnv = "env"
	SourceAppEnv    = "apps.<app>.env"
	// SourceHLDefault is a value of defaults.EnvDefaults nothing else set.
	SourceHLDefault = "hl default"
)

// envDefaults are the names in defaults.EnvDefaults that apply to the app, sorted: the ones
// neither the shared env, the app's env nor the app's own .env sets (as for the host's TZ).
func (c *Config) envDefaults(name string, a *App) []string {
	var out []string
	for k := range defaults.EnvDefaults {
		if _, ok := c.Env[k]; ok {
			continue
		}
		if _, ok := a.Env[k]; ok {
			continue
		}
		if setsVar(c.EnvFile(name, a), k) {
			continue
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// BackupConfigured reports whether someone chose where the app's backups go: a non-empty
// BACKUP_LOCATION in its env, the shared env or its own .env (in the order they win). hl's
// default doesn't count, nor does the shell's environment.
func (c *Config) BackupConfigured(name string) bool {
	a := c.Apps[name]
	for _, env := range []map[string]string{a.Env, c.Env} {
		if v, ok := env[defaults.BackupLocationVar]; ok {
			return v != ""
		}
	}
	v, _ := EnvFileValue(c.EnvFile(name, a), defaults.BackupLocationVar)
	return v != ""
}

// DotEnvBackupLocation is the BACKUP_LOCATION the app's own .env gives it, "" when it sets
// none or hl.yml (the app's env or the shared one) overrides it.
func (c *Config) DotEnvBackupLocation(name string) string {
	a := c.Apps[name]
	for _, env := range []map[string]string{a.Env, c.Env} {
		if _, ok := env[defaults.BackupLocationVar]; ok {
			return ""
		}
	}
	v, _ := EnvFileValue(c.EnvFile(name, a), defaults.BackupLocationVar)
	return v
}

// EnvVar is one variable hl gives an app's compose files: its value (expanded), the value as
// written in hl.yml, and where it came from (a Source* constant). Overrides is the source it
// replaced, if any (an app's env over the shared one).
type EnvVar struct {
	Name, Value, Raw, Source, Overrides string
}

// EnvVars is AppEnv with where each value came from: one entry per name, the HL_* values
// first, then the others sorted by name.
func (c *Config) EnvVars(name string, a *App) []EnvVar {
	env := c.AppEnv(name, a)
	byName := map[string]*EnvVar{}
	var order []string
	add := func(k, raw, source string) {
		if v, ok := byName[k]; ok {
			v.Raw, v.Overrides, v.Source = raw, v.Source, source
			return
		}
		byName[k] = &EnvVar{Name: k, Raw: raw, Source: source}
		order = append(order, k)
	}
	for _, k := range hlVars {
		add(k, "", SourceHL)
	}
	if tz, source := c.hostTZ(name, a); tz != "" {
		add(defaults.TZEnv, "", source)
	}
	for _, k := range c.envDefaults(name, a) {
		add(k, defaults.EnvDefaults[k], SourceHLDefault)
	}
	for _, src := range []struct {
		m      map[string]string
		source string
	}{{c.Env, SourceSharedEnv}, {a.Env, SourceAppEnv}} {
		keys := make([]string, 0, len(src.m))
		for k := range src.m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			add(k, src.m[k], src.source)
		}
	}
	add(defaults.AppKeepVar, "", SourceHL)
	// The value in effect is the last one AppEnv gives (as for the process env).
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		byName[k].Value = v
	}
	sort.SliceStable(order[len(hlVars):], func(i, j int) bool { return order[len(hlVars)+i] < order[len(hlVars)+j] })
	out := make([]EnvVar, 0, len(order))
	for _, k := range order {
		out = append(out, *byName[k])
	}
	return out
}

// AppEnv is what the app's compose files can interpolate, as KEY=VALUE: the
// HL_* values, the host's TZ and defaults.EnvDefaults when nothing else sets them
// (hostTZ, envDefaults), then the shared env, then the app's own (later ones win), and last
// BACKUP_KEEP_LAST, which is always hl's (defaults.AppKeepVar).
// Values may refer to HL_* and to the shell's environment as ${NAME}.
func (c *Config) AppEnv(name string, a *App) []string {
	hl := map[string]string{
		"HL_APP":    name,
		"HL_URL":    c.URL(name, a),
		"HL_PREFIX": c.Prefix(name, a),
		"HL_HOST":   c.Host(name, a),

		defaults.DataVar:    c.DataDir(name),
		defaults.BackupsVar: c.BackupsDir(name),
	}
	expand := func(v string) string {
		return os.Expand(v, func(key string) string {
			if v, ok := hl[key]; ok {
				return v
			}
			return os.Getenv(key)
		})
	}
	env := make([]string, 0, len(hl)+len(c.Env)+len(a.Env)+1)
	for _, k := range hlVars {
		env = append(env, k+"="+hl[k])
	}
	if tz, _ := c.hostTZ(name, a); tz != "" {
		env = append(env, defaults.TZEnv+"="+tz)
	}
	for _, k := range c.envDefaults(name, a) {
		env = append(env, k+"="+expand(defaults.EnvDefaults[k]))
	}
	for _, m := range []map[string]string{c.Env, a.Env} {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := m[k]
			if k == defaults.BackupLocationVar && v == defaults.OldBackupLocation {
				v = defaults.EnvDefaults[k]
			}
			env = append(env, k+"="+expand(v))
		}
	}
	return append(env, defaults.AppKeepVar+"="+defaults.AppKeepValue)
}

// AddApp appends an app to <dir>/hl.yml, keeping the file's comments and order.
func AddApp(dir, name string, a *App) error {
	return editApps(dir, func(apps *yaml.Node) error {
		for i := 0; i < len(apps.Content); i += 2 {
			if apps.Content[i].Value == name {
				return fmt.Errorf("app %q is already in %s", name, FileName)
			}
		}
		var v yaml.Node
		if err := v.Encode(a); err != nil {
			return err
		}
		apps.Content = append(apps.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name}, &v)
		return nil
	})
}

// RemoveApp deletes an app from <dir>/hl.yml.
func RemoveApp(dir, name string) error {
	return editApps(dir, func(apps *yaml.Node) error {
		for i := 0; i < len(apps.Content); i += 2 {
			if apps.Content[i].Value == name {
				apps.Content = append(apps.Content[:i], apps.Content[i+2:]...)
				return nil
			}
		}
		return fmt.Errorf("no app %q in %s", name, FileName)
	})
}

// RenameApp renames app old to new in <dir>/hl.yml, keeping its settings, comments and place.
// The result is checked first (a name clash, a reserved name); on a problem hl.yml is unchanged.
func RenameApp(dir, old, new string) error {
	return locked(dir, func() error { return renameApp(dir, old, new) })
}

func renameApp(dir, old, new string) error {
	path := filepath.Join(dir, FileName)
	out, err := edited(path, func(root *yaml.Node) error {
		apps := lookup(root, "apps")
		if apps == nil || apps.Kind != yaml.MappingNode {
			return fmt.Errorf("no app %q in %s", old, FileName)
		}
		var key *yaml.Node
		for i := 0; i+1 < len(apps.Content); i += 2 {
			switch apps.Content[i].Value {
			case new:
				return fmt.Errorf("app %q is already in %s", new, FileName)
			case old:
				key = apps.Content[i]
			}
		}
		if key == nil {
			return fmt.Errorf("no app %q in %s", old, FileName)
		}
		key.Value = new
		return nil
	})
	if err != nil {
		return err
	}
	if ps := Check(out); len(ps) > 0 {
		return fmt.Errorf("%s not changed: %w", FileName, &ProblemsError{File: path, Problems: ps})
	}
	return writeKeepMode(path, out)
}

func editApps(dir string, edit func(apps *yaml.Node) error) error {
	return editFile(dir, func(root *yaml.Node) error {
		apps := lookup(root, "apps")
		if apps == nil {
			apps = &yaml.Node{Kind: yaml.MappingNode}
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "apps"}, apps)
		}
		if apps.Kind != yaml.MappingNode {
			// `apps:` with nothing under it, or `apps: {}`.
			*apps = yaml.Node{Kind: yaml.MappingNode, HeadComment: apps.HeadComment, LineComment: apps.LineComment}
		}
		apps.Style = 0
		return edit(apps)
	})
}

// Template is the start of the hl.yml `hl init` writes: only what every homelab needs. WriteNew
// adds projects, strip_prefix and the proxy settings that differ from the defaults; every other
// setting is in docs/reference.md, not here.
const Template = `# hl homelab. hl commands change it (hl add, hl set, ...); hl status <app> shows the values,
# docs/reference.md lists every setting. hl reads it on every command.

version: 2

apps: {}
`

// Home finds the homelab folder: the --home flag, $HL_HOME, the nearest
// folder above the current one with an hl.yml, then the default set by `hl init`.
func Home(flag string) (string, error) {
	if flag != "" {
		return filepath.Abs(expandHome(flag))
	}
	if env := os.Getenv(defaults.HomeEnv); env != "" {
		return filepath.Abs(expandHome(env))
	}
	if wd, err := os.Getwd(); err == nil {
		for d := wd; ; d = filepath.Dir(d) {
			if _, err := os.Stat(filepath.Join(d, FileName)); err == nil {
				return d, nil
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	if b, err := os.ReadFile(defaultHomeFile()); err == nil {
		if d := strings.TrimSpace(string(b)); d != "" {
			return d, nil
		}
	}
	return "", errors.New("no homelab found - create one with `hl init <folder>`, or point to it with --home or $" + defaults.HomeEnv)
}

// DefaultHome is the homelab `hl init` recorded as the default, "" when there is none.
func DefaultHome() string {
	b, err := os.ReadFile(defaultHomeFile())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// SetDefaultHome records dir as the homelab used outside any homelab folder.
func SetDefaultHome(dir string) error {
	f := defaultHomeFile()
	if err := os.MkdirAll(filepath.Dir(f), defaults.DataDirMode); err != nil {
		return err
	}
	return fsutil.WriteFile(f, []byte(dir+"\n"), defaults.FileMode)
}

// DefaultHomeFile is where `hl init` records the default homelab.
func DefaultHomeFile() string { return defaultHomeFile() }

func defaultHomeFile() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(base, defaults.UserConfigDir, defaults.HomeFile)
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return filepath.Join(h, strings.TrimPrefix(p, "~"))
		}
	}
	return p
}

// Validate checks the values hl can't work with, and clashes between apps and
// settings. Every problem is reported (a *ProblemsError); Check adds their lines.
func (c *Config) Validate() error {
	if c.Version > defaults.ConfigVersion {
		return tooNew(c.Version)
	}
	ps := &problems{}
	if c.Name != "" && !labNameRE.MatchString(c.Name) {
		ps.add("name", "%q: use lowercase letters, digits and '-'", c.Name)
	}
	p := c.Proxy
	ip := net.ParseIP(p.Bind)
	if ip == nil {
		ps.add("proxy.bind", "%q is not an IP address - use 127.0.0.1 (this machine) or 0.0.0.0 (your network)", p.Bind)
	}
	if p.Port < 1 || p.Port > 65535 {
		ps.add("proxy.port", "%d is not a port (1-65535)", p.Port)
	}
	if !hostRE.MatchString(p.Domain) {
		ps.add("proxy.domain", "%q is not a host name like localhost or home.example.com", p.Domain)
	}
	if r := p.Routing; r != RoutingPath && r != RoutingHost {
		ps.add("proxy.routing", "%q is not path or host", r)
	}
	if p.Subnet != "" {
		if _, _, err := net.ParseCIDR(p.Subnet); err != nil {
			ps.add("proxy.subnet", "%q is not a subnet like 172.30.0.0/16", p.Subnet)
		}
	}
	if p.Image == "" || strings.ContainsAny(p.Image, " \t") {
		ps.add("proxy.image", "%q is not an image name like %s", p.Image, defaults.DefaultProxyImage)
	}
	// validateProjects' messages start with the key: "projects: ...".
	if err := c.validateProjects(); err != nil {
		key, msg, _ := strings.Cut(err.Error(), ": ")
		ps.add(key, "%s", msg)
	}
	for k := range c.Env {
		if !envKeyRE.MatchString(k) {
			ps.add("env."+k, "%q is not a valid variable name", k)
		}
	}

	ids := map[string]string{}
	hosts := map[string]string{}
	for _, name := range c.Names() {
		a := c.Apps[name]
		key := "apps." + name
		if err := ValidName(name); err != nil {
			ps.add(key, "%s", strings.TrimPrefix(err.Error(), fmt.Sprintf("app name %q", name)+": "))
			continue
		}
		if c.ProjectName(name) == c.Proxy.Project {
			ps.add(key, "its compose project %s is the proxy's - rename the app", c.ProjectName(name))
		}
		if other, ok := ids[ID(name)]; ok {
			ps.add(key, "runs as the same Docker project as %q (%s) - rename one", other, c.ProjectName(name))
		}
		ids[ID(name)] = name
		if a == nil || a.Path == "" {
			ps.add(key, "path is required: the app's folder, e.g. path: ~/code/%s", name)
			continue
		}
		routing := c.Routing(a)
		switch routing {
		case RoutingPath, RoutingHost, RoutingNone:
		default:
			ps.add(key+".routing", "%q is not path, host or none", a.Routing)
		}
		if a.Host != "" && !hostRE.MatchString(a.Host) {
			ps.add(key+".host", "%q is not a host name like %s.example.com", a.Host, name)
		}
		if a.Port < 0 || a.Port > 65535 {
			ps.add(key+".port", "%d is not a port (1-65535)", a.Port)
		}
		if a.Service != "" && !serviceRE.MatchString(a.Service) {
			ps.add(key+".service", "%q is not a compose service name", a.Service)
		}
		for k := range a.Env {
			if !envKeyRE.MatchString(k) {
				ps.add(key+".env."+k, "%q is not a valid variable name", k)
			}
		}
		// Path routing needs no check: the prefix is /<app>, and app names differ.
		switch routing {
		case RoutingHost:
			h := strings.ToLower(c.Host(name, a))
			if other, ok := hosts[h]; ok {
				ps.add(key, "has the same host %s as %s - give it another: `hl set %s host=<name>`", h, other, name)
			}
			hosts[h] = strconv.Quote(name)
		}
	}
	return ps.err()
}

// problems collects what Validate finds.
type problems struct{ list []Problem }

func (ps *problems) add(key, format string, a ...any) {
	ps.list = append(ps.list, Problem{Key: key, Message: fmt.Sprintf(format, a...)})
}

func (ps *problems) err() error {
	if len(ps.list) == 0 {
		return nil
	}
	return &ProblemsError{File: FileName, Problems: ps.list}
}

// NotFoundError is a homelab folder without an hl.yml.
type NotFoundError struct{ Dir string }

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("no %s in %s - run `hl init %s` to create it, or pass --home <homelab folder>", FileName, e.Dir, e.Dir)
}
