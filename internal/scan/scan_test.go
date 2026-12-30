package scan

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// lab is a homelab and a projects folder in a temp home whose path has spaces.
type lab struct {
	t        *testing.T
	home     string
	projects string
	cfg      *config.Config
}

func newLab(t *testing.T, hlyml string) *lab {
	t.Helper()
	home := filepath.Join(t.TempDir(), "a home with spaces")
	t.Setenv("HOME", home)
	l := &lab{t: t, home: home, projects: filepath.Join(home, "my code")}
	l.mkdir("homelab")
	l.mkdir("my code")
	if err := os.WriteFile(filepath.Join(home, "homelab", config.FileName), []byte(hlyml), 0o644); err != nil {
		t.Fatal(err)
	}
	l.load()
	return l
}

func (l *lab) mkdir(rel string) string {
	d := filepath.Join(l.home, rel)
	if err := os.MkdirAll(d, 0o755); err != nil {
		l.t.Fatal(err)
	}
	return d
}

func (l *lab) app(rel string) {
	d := l.mkdir(rel)
	if err := os.WriteFile(filepath.Join(d, "compose.yaml"), []byte("services: {}\n"), 0o644); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) load() {
	c, err := config.Load(filepath.Join(l.home, "homelab"))
	if err != nil {
		l.t.Fatal(err)
	}
	l.cfg = c
}

func names(fs []Folder) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Name+"="+f.Path)
	}
	return strings.Join(out, " ")
}

func TestCompareFindsNewAndGone(t *testing.T) {
	l := newLab(t, `
projects: ["~/my code", ../missing]
ignore: [scratch-*]
apps:
  blog: {path: ~/my code/blog}
  gone: {path: ../my code/gone}
  elsewhere: {path: /nowhere/at/all}
`)
	l.app("my code/blog")
	l.app("my code/New_Site")
	l.app("my code/scratch-1")
	l.app("my code/.hidden")
	l.app("my code/node_modules")
	l.app("my code/opted-out")
	if err := os.WriteFile(filepath.Join(l.projects, "opted-out", defaults.IgnoreFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	l.mkdir("my code/library")      // no compose file
	l.app("my code/group/deep-app") // one level only: nested groups aren't looked into

	d, err := Compare(l.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(d.New); got != "new_site=~/my code/New_Site" {
		t.Errorf("New = %s", got)
	}
	if strings.Join(d.Gone, ",") != "gone" || strings.Join(d.Kept, ",") != "blog" {
		t.Errorf("Gone = %v, Kept = %v (elsewhere is outside projects and left alone)", d.Gone, d.Kept)
	}
	if strings.Join(d.MissingRoots, ",") != "../missing" {
		t.Errorf("MissingRoots = %v", d.MissingRoots)
	}
}

func TestMissingProjectsFolderRemovesNothing(t *testing.T) {
	l := newLab(t, "projects: [../unmounted]\napps:\n  a: {path: ../unmounted/a}\n")
	d, err := Compare(l.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Gone) != 0 || len(d.MissingRoots) != 1 {
		t.Errorf("%+v", d)
	}
}

func TestAppName(t *testing.T) {
	for in, want := range map[string]string{"My App": "my-app", "my-app.io": "my-app.io", "_x": "x", "日本": "--"} {
		if got := AppName(in); got != want && (want != "--" || got != "") {
			t.Errorf("AppName(%q) = %q, want %q", in, got, want)
		}
	}
}

func model(services map[string][]int) *compose.Model {
	m := &compose.Model{Services: map[string]compose.Service{}}
	for s, ports := range services {
		var ps []compose.Port
		for _, p := range ports {
			ps = append(ps, compose.Port{Target: p})
		}
		m.Services[s] = compose.Service{Ports: ps}
	}
	return m
}

func TestPlan(t *testing.T) {
	l := newLab(t, `
projects: ["~/my code"]
apps:
  same: {path: ~/my code/same, service: web, port: 80}
  moved-port: {path: ~/my code/moved-port, service: web, port: 80}
  renamed: {path: ~/my code/renamed, service: web, port: 80}
  unpinned: {path: ~/my code/unpinned}
  broken: {path: ~/my code/broken, service: web, port: 80}
  gone: {path: ~/my code/gone, service: web, port: 80}
  old-blog: {path: ~/my code/old-blog, service: site, port: 4000, env: {A: b}}
  twin-a: {path: ~/my code/twin-a, service: web, port: 7000}
  twin-b: {path: ~/my code/twin-b, service: web, port: 7000}
`)
	for _, a := range []string{"same", "moved-port", "renamed", "unpinned", "broken", "new-one", "two-ui", "no-port", "Same", "Proxy", "cache", "server", "new-blog", "twin"} {
		l.app("my code/" + a)
	}
	models := map[string]*compose.Model{
		"same":       model(map[string][]int{"web": {80}, "db": nil}),
		"moved-port": model(map[string][]int{"web": {3000}}),
		"renamed":    model(map[string][]int{"frontend": {8080}, "api": {9000}}),
		"new-one":    model(map[string][]int{"app": {5000}}),
		"two-ui":     model(map[string][]int{"a": {1}, "b": {2}}),
		"no-port":    model(map[string][]int{"worker": nil}),
		"cache":      model(map[string][]int{"cache": {6380}}),
		"server":     model(map[string][]int{"server": {8080}}),
		"new-blog":   model(map[string][]int{"site": {4000}}),
		"twin":       model(map[string][]int{"web": {7000}}),
	}
	calls := 0
	fn := func(name string, a *config.App) (*compose.Model, error) {
		calls++
		if name == "unpinned" {
			t.Error("an app without a pinned service needs no compose call")
		}
		if m, ok := models[name]; ok {
			return m, nil
		}
		return nil, errors.New("compose says no")
	}
	d, err := Compare(l.cfg)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range Plan(l.cfg, d, fn, nil) {
		line := string(a.Kind) + " " + a.Name
		switch a.Kind {
		case Add, Update:
			line += " " + a.Service + ":" + strconv.Itoa(a.Port)
		case Skip:
			line += " (" + a.Reason + ")"
		case Move:
			line += " " + a.Old + " -> " + a.Path
		}
		got = append(got, line)
	}
	want := []string{
		"add new-one app:5000",
		"add server server:8080",
		"skip cache (not a web app? (service cache, port 6380) - run it without the proxy: hl add ~/'my code/cache' routing=none, or skip it for good: hl set ignore+=cache)",
		"add twin web:7000", // two apps it could be: not a move
		"move old-blog ~/my code/old-blog -> ~/my code/new-blog",
		"remove gone",
		"remove twin-a",
		"remove twin-b",
		"update moved-port web:3000",
		"update renamed frontend:8080",
		"skip same (an app named same already exists",
		"skip proxy (proxy is a name hl keeps for itself",
		"skip no-port (no service publishes a port",
		"skip two-ui (several services publish ports",
		"skip broken (can't read its compose file: compose says no)",
	}
	all := strings.Join(got, "\n")
	for _, w := range want {
		if !strings.Contains(all, w) {
			t.Errorf("plan lacks %q:\n%s", w, all)
		}
	}
	if len(got) != len(want) {
		t.Errorf("plan has %d actions, want %d:\n%s", len(got), len(want), all)
	}
	if !strings.HasPrefix(got[0], "add") || !strings.HasPrefix(got[len(got)-1], "skip") {
		t.Errorf("order: adds first, skips last:\n%s", all)
	}
}

func TestIgnoreEntry(t *testing.T) {
	for _, name := range []string{"blog", "my [old] app", "a*b?c", `back\slash`} {
		e := IgnoreEntry(name)
		if ok, err := filepath.Match(e, name); !ok || err != nil {
			t.Errorf("%q: %q doesn't match it (%v)", name, e, err)
		}
		if ok, _ := filepath.Match(e, name+"x"); ok {
			t.Errorf("%q: %q matches more than the name", name, e)
		}
	}
	cfg := &config.Config{Dir: "/lab", Projects: []string{"/code"}}
	if !InProjects(cfg, "/code/blog") || InProjects(cfg, "/elsewhere/blog") || InProjects(cfg, "/code") {
		t.Error("InProjects")
	}
}

func TestSharedPrefixes(t *testing.T) {
	for _, c := range []struct {
		folders []string
		want    string
	}{
		{[]string{"project__blog", "project__wiki", "project__notes", "tools"}, "project__"},
		{[]string{"project__blog"}, ""},                     // one folder: nothing shared
		{[]string{"my-blog", "my-wiki", "a", "b", "c"}, ""}, // fewer than half
		{[]string{"my-blog", "my-wiki", "other"}, "my-"},
		{[]string{"a-b-x", "a-b-y", "a-c"}, "a-"},                  // the one most folders share
		{[]string{"x_one", "x_two", "y-three", "y-four"}, "x_,y-"}, // two groups
		{[]string{"pre-blog", "pre-wiki", "blog"}, ""},             // stripping would clash
		{[]string{"plain", "names"}, ""},
		{[]string{"svc-", "svc-a"}, ""},                   // nothing left after svc- in one
		{[]string{"lab__a", "lab__b", "lab__a"}, "lab__"}, // duplicates count once
	} {
		if got := strings.Join(SharedPrefixes(c.folders), ","); got != c.want {
			t.Errorf("SharedPrefixes(%q) = %q, want %q", c.folders, got, c.want)
		}
	}
}

func TestEnvFolders(t *testing.T) {
	cfg := &config.Config{Env: map[string]string{"SHARED": "$HL_DATA/cache/x"}}
	a := &config.App{Env: map[string]string{"B": "${HL_DATA}/backups", "C": "/srv/x", "D": "${HL_DATAX}/y", "E": "${HL_PREFIX}"}}
	got := envFolders(cfg, a)
	if len(got) != 2 || !got["backups"] || !got["cache"] {
		t.Errorf("envFolders = %v", got)
	}
	if got := envFolders(&config.Config{}, &config.App{Env: map[string]string{"DATA_LOCATION": "${HL_DATA}"}}); !got[""] {
		t.Errorf("DATA_LOCATION: %v", got)
	}
	// No BACKUP_LOCATION in hl.yml: hl's default (${HL_DATA}/backups) still puts backups there.
	if got := envFolders(&config.Config{}, &config.App{}); len(got) != 1 || !got["backups"] {
		t.Errorf("default BACKUP_LOCATION: %v", got)
	}
	// Set elsewhere (homelab-wide or the app's own): the default doesn't apply.
	for _, c := range []struct{ shared, own map[string]string }{
		{map[string]string{"BACKUP_LOCATION": "/mnt/drive/${HL_APP}"}, nil},
		{nil, map[string]string{"BACKUP_LOCATION": "/mnt/drive/x"}},
	} {
		if got := envFolders(&config.Config{Env: c.shared}, &config.App{Env: c.own}); got["backups"] {
			t.Errorf("BACKUP_LOCATION set (%v, %v): %v", c.shared, c.own, got)
		}
	}
}

// The homelab's generated files are never an app, even in a projects folder that covers them.
func TestCompareSkipsGenerated(t *testing.T) {
	lab := t.TempDir()
	for _, f := range []string{"generated/compose.yml", "generated/proxy/compose.yml", "blog/compose.yml"} {
		p := filepath.Join(lab, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d, err := Compare(&config.Config{Dir: lab, Projects: []string{lab, filepath.Join(lab, "generated")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.New) != 1 || d.New[0].Name != "blog" {
		t.Errorf("new: %+v", d.New)
	}
}
