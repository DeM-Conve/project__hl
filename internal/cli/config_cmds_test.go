package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/config"
)

// fakeDockerModelEnv names the file fakeDocker's `docker` prints as the compose model.
const fakeDockerModelEnv = "HL_TEST_DOCKER_MODEL"

// fakeDocker puts a `docker` on PATH that answers `compose ... config --format json` with
// model (a compose model as JSON) and does nothing for anything else.
func fakeDocker(t *testing.T, model string) {
	t.Helper()
	bin := t.TempDir()
	m := filepath.Join(bin, "model.json")
	if err := os.WriteFile(m, []byte(model), 0o644); err != nil {
		t.Fatal(err)
	}
	linkFake(t, bin, "docker")
	t.Setenv(fakeDockerModelEnv, m)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// modelDocker is fakeDocker's `docker`.
func modelDocker(model string, args []string) int {
	if strings.Contains(strings.Join(args, " "), "config --format json") {
		b, err := os.ReadFile(model)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		_, _ = os.Stdout.Write(b)
	}
	return 0
}

// homelab makes a homelab folder with hl.yml = body and an app folder ~/code/my-app (with a
// compose file) in a temp home, and points hl at it.
func homelab(t *testing.T, body string) (home, appDir string) {
	t.Helper()
	user := t.TempDir()
	t.Setenv("HOME", user)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(user, ".config"))
	home = filepath.Join(user, "homelab")
	appDir = filepath.Join(user, "code", "my-app")
	for _, d := range []string{home, appDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(appDir, "compose.yml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, config.FileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HL_HOME", home)
	return home, appDir
}

// run runs hl with args, stdin as its input, and returns what it printed (stdout and stderr
// together) and its error.
func run(t *testing.T, stdin string, args ...string) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = w, w
	done := make(chan string)
	go func() {
		var b bytes.Buffer
		_, _ = io.Copy(&b, r)
		done <- b.String()
	}()
	c := root()
	c.SetArgs(args)
	c.SetIn(strings.NewReader(stdin))
	runErr := c.Execute()
	_ = w.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	return <-done, runErr
}

// onTerminal makes hl believe stdin is a terminal for the rest of the test.
func onTerminal(t *testing.T) {
	old := stdinTerminal
	stdinTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { stdinTerminal = old })
}

func hlYML(t *testing.T, home string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(home, config.FileName))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const oneService = `{"services": {"web": {"ports": [{"target": 80, "published": "8080"}]}}}`

func TestAddUpgradesOldFileWithAMessage(t *testing.T) {
	fakeDocker(t, oneService)
	home, appDir := homelab(t, "# my homelab\napps: {}\n")
	out, err := run(t, "", "add", appDir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "upgraded hl.yml to version 2") {
		t.Errorf("no upgrade message:\n%s", out)
	}
	got := hlYML(t, home)
	if !strings.Contains(got, "version: 2") || !strings.Contains(got, "# my homelab") || !strings.Contains(got, "my-app:") {
		t.Errorf("hl.yml after add:\n%s", got)
	}
	// A current file: no message.
	if out, err := run(t, "", "remove", "my-app"); err != nil || strings.Contains(out, "upgraded") {
		t.Errorf("remove: %v\n%s", err, out)
	}
}

// Every command checks hl.yml and lists every problem with its line; there is no separate check.
func TestEveryCommandChecksHlYml(t *testing.T) {
	home, _ := homelab(t, "version: 2\nproxy:\n  bnd: 0.0.0.0\napps:\n  my-app: {path: ~/code/my-app, port: 0}\n")
	out, err := run(t, "", "status")
	if err == nil {
		t.Fatalf("want the problems:\n%s", out)
	}
	for _, want := range []string{
		filepath.Join(home, "hl.yml") + `:3:3: proxy.bnd: unknown key - did you mean "bind"?`,
		":5:39: apps.my-app.port: 0 is not a port",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in:\n%v", want, err)
		}
	}
}

func TestSetAndRemove(t *testing.T) {
	home, _ := homelab(t, "# my homelab\napps:\n  my-app:\n    path: ~/code/my-app  # the folder\n")
	out, err := run(t, "", "set", "my-app", "routing=host", "port=8080", "env.TZ=UTC")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"set apps.my-app.port = 8080", "upgraded hl.yml to version 2", "hl up my-app"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	got := hlYML(t, home)
	for _, want := range []string{"# my homelab", "# the folder", "routing: host", "port: 8080", "TZ: UTC", "version: 2"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}

	if out, err := run(t, "", "set", "my-app", "port=", "env.TZ="); err != nil || !strings.Contains(out, "unset apps.my-app.port") {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := hlYML(t, home); strings.Contains(got, "port:") || strings.Contains(got, "TZ") || !strings.Contains(got, "# the folder") {
		t.Errorf("after unset:\n%s", got)
	}

	before := hlYML(t, home)
	for _, args := range [][]string{
		{"set", "my-app", "routing=sideways"},
		{"set", "my-app", "port"},
		{"set", "my-app", "compose+="},
		{"set", "nope", "port=1"},
		{"set", "my-app", "path="},
	} {
		if out, err := run(t, "", args...); err == nil {
			t.Errorf("%v: expected an error\n%s", args, out)
		}
	}
	if hlYML(t, home) != before {
		t.Error("a refused change was written")
	}
}

func TestSetProxyAndSharedEnv(t *testing.T) {
	home, _ := homelab(t, "version: 2\n# the proxy\nproxy:\n  bind: 127.0.0.1  # loopback\napps:\n  my-app:\n    path: ~/code/my-app\n")
	out, err := run(t, "", "set", "proxy", "port=8082", "subnet=172.31.0.0/16", "bind=0.0.0.0")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"set proxy.port = 8082", "set proxy.subnet = 172.31.0.0/16", "apply it: hl down, then hl up"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	out, err = run(t, "", "set", "env.TZ=Europe/Berlin", "env.LANG=C.UTF-8")
	if err != nil || !strings.Contains(out, "set env.TZ = Europe/Berlin") || !strings.Contains(out, "apply it: hl up (") {
		t.Fatalf("%v\n%s", err, out)
	}
	got := hlYML(t, home)
	for _, want := range []string{"# the proxy", "bind: 0.0.0.0 # loopback", "port: 8082", "subnet: 172.31.0.0/16", "TZ: Europe/Berlin", "LANG: C.UTF-8"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}

	// The port is in every app's HL_URL: the apps need hl up too; the bind isn't.
	if out, err := run(t, "", "set", "proxy", "port="); err != nil || !strings.Contains(out, "unset proxy.port") || !strings.Contains(out, "apply it: hl up (the proxy, then the apps") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := run(t, "", "set", "proxy", "bind=0.0.0.0"); err != nil || !strings.Contains(out, "apply it: hl up proxy\n") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := run(t, "", "set", "env.TZ="); err != nil || !strings.Contains(out, "unset env.TZ") {
		t.Fatalf("%v\n%s", err, out)
	}
	if out, err := run(t, "", "set", "env="); err != nil || !strings.Contains(out, "unset env") {
		t.Fatalf("%v\n%s", err, out)
	}
	got = hlYML(t, home)
	if strings.Contains(got, "port:") || strings.Contains(got, "TZ") || strings.Contains(got, "LANG") || !strings.Contains(got, "subnet:") {
		t.Errorf("after unset:\n%s", got)
	}

	before := hlYML(t, home)
	for _, args := range [][]string{
		{"set", "proxy", "port=0"},
		{"set", "proxy", "debug=maybe"},
		{"set", "proxy", "dashboard=true"},
		{"set", "proxy"},
		{"set", "projects+="},
		{"set", "port=80"},
		{"set", "my-app"},
		{"set", "proxy"},
		{"set", "port"},
	} {
		if out, err := run(t, "", args...); err == nil {
			t.Errorf("%v: expected an error\n%s", args, out)
		}
	}
	if hlYML(t, home) != before {
		t.Error("a refused change was written")
	}

	// Completion: the first argument offers apps, proxy and the shared keys; then the scope's keys.
	out, _ = run(t, "", "__complete", "set", "")
	for _, want := range []string{"my-app\n", "proxy\n", "env.\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("complete set: missing %q:\n%s", want, out)
		}
	}
	out, _ = run(t, "", "__complete", "set", "proxy", "")
	if !strings.Contains(out, "subnet=\n") || strings.Contains(out, "prefix=") {
		t.Errorf("complete set proxy:\n%s", out)
	}
	out, _ = run(t, "", "__complete", "set", "env.TZ=UTC", "")
	if !strings.Contains(out, "env.\n") || strings.Contains(out, "port") {
		t.Errorf("complete set env.TZ=UTC:\n%s", out)
	}
}

// compose+= on an app that names no compose file keeps the one compose picks.
func TestSetComposeAddKeepsTheDetectedFile(t *testing.T) {
	home, appDir := homelab(t, "version: 2\napps:\n  my-app:\n    path: ~/code/my-app\n")
	if err := os.WriteFile(filepath.Join(appDir, "compose.dev.yml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "", "set", "my-app", "compose+=compose.dev.yml")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := hlYML(t, home); !strings.Contains(got, "compose: [compose.yml, compose.dev.yml]") {
		t.Errorf("want the detected file first:\n%s", got)
	}
	if strings.Contains(out, "compose = compose.yml") {
		t.Errorf("the seeded file is not a change of the user's:\n%s", out)
	}
	if out, err := run(t, "", "set", "my-app", "compose-=compose.dev.yml"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := hlYML(t, home); !strings.Contains(got, "compose: [compose.yml]") {
		t.Errorf("after -=:\n%s", got)
	}

	// hl add does the same.
	fakeDocker(t, oneService)
	other := filepath.Join(filepath.Dir(appDir), "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"docker-compose.yml", "compose.dev.yml"} {
		if err := os.WriteFile(filepath.Join(other, f), []byte("services: {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := run(t, "", "add", other, "compose+=compose.dev.yml"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := hlYML(t, home); !strings.Contains(got, "- docker-compose.yml\n      - compose.dev.yml") {
		t.Errorf("hl add compose+=:\n%s", got)
	}
}

func TestRemoveFromAppNamedLikeASharedKey(t *testing.T) {
	home, _ := homelab(t, "version: 2\nenv:\n  TZ: UTC\napps:\n  env.tz:\n    path: ~/code/my-app\n    prefix: /x\n")
	if out, err := run(t, "", "set", "env.tz", "prefix="); err != nil || !strings.Contains(out, "unset apps.env.tz.prefix") {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := hlYML(t, home); !strings.Contains(got, "TZ: UTC") || strings.Contains(got, "prefix") {
		t.Errorf("after unset:\n%s", got)
	}
}

const twoServices = `{"services": {
  "db":  {"ports": [{"target": 5432, "published": "5432"}]},
  "web": {"ports": [{"target": 80, "published": "8080"}, {"target": 443, "published": "8443"}, {"target": 80, "published": "8081"}]}
}}`

func TestAddAsksWhenItHasToGuess(t *testing.T) {
	fakeDocker(t, twoServices)
	home, appDir := homelab(t, "version: 2\napps: {}\n")
	onTerminal(t)
	// Enter takes the usual pick (web); then port 2 of 80, 443.
	out, err := run(t, "\n2\n", "add", appDir)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"Which one should the proxy forward to?", "db  (container port 5432)", "web  (container port 80, 443)", "choice [2]", "Which container port"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
	if got := hlYML(t, home); !strings.Contains(got, "service: web") || !strings.Contains(got, "port: 443") {
		t.Errorf("hl.yml:\n%s", got)
	}
}

func TestAddPicksByNumberAndFlagsWin(t *testing.T) {
	fakeDocker(t, twoServices)
	home, appDir := homelab(t, "version: 2\napps: {}\n")
	onTerminal(t)
	if out, err := run(t, "1\n", "add", appDir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got := hlYML(t, home); !strings.Contains(got, "service: db") || !strings.Contains(got, "port: 5432") {
		t.Errorf("hl.yml:\n%s", got)
	}
	// Flags: no question at all.
	out, err := run(t, "", "add", appDir, "name=my-app-2", "service=web", "port=80")
	if err != nil || strings.Contains(out, "choose") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestAddWithoutTerminalNamesTheFlag(t *testing.T) {
	fakeDocker(t, twoServices)
	home, appDir := homelab(t, "version: 2\napps: {}\n")
	before := hlYML(t, home)
	// web is a usual web name, so it is picked; its two ports still need --port.
	out, err := run(t, "", "add", appDir)
	if err == nil || !strings.Contains(err.Error(), "service web publishes several ports (80, 443) - name the container port") ||
		!strings.Contains(out, "several services publish ports (db, web); picked web - add service=<name> to route another") {
		t.Errorf("err = %v\n%s", err, out)
	}
	_, err = run(t, "", "add", appDir, "service=web")
	if err == nil || !strings.Contains(err.Error(), "service web publishes several ports (80, 443) - name the container port, e.g. port=80") {
		t.Errorf("err = %v", err)
	}
	_, err = run(t, "", "add", appDir, "service=nope")
	if err == nil || !strings.Contains(err.Error(), `no service "nope"`) {
		t.Errorf("err = %v", err)
	}
	if hlYML(t, home) != before {
		t.Error("hl.yml changed by a failed add")
	}
	// One service with one port needs no question, terminal or not.
	fakeDocker(t, oneService)
	if out, err := run(t, "", "add", appDir); err != nil || !strings.Contains(out, "service web, port 80") {
		t.Errorf("%v\n%s", err, out)
	}
}

// Removed flags say so, and what replaced them, and exit 2.
func TestRemovedFlags(t *testing.T) {
	f := newFake(t)
	f.lab("lab", "apps: {}\n")
	for _, c := range []struct {
		args []string
		want []string
	}{
		{[]string{"status", "--settings"}, []string{"hl status --settings was removed", "hl.yml"}},
		{[]string{"backup", "--list", "notes"}, []string{"hl backup --list was removed: use hl restore <app>"}},
		{[]string{"backup", "--tag", "v2", "notes"}, []string{"hl backup --tag was removed", "hint: hl makes no tagged backups", "hl backup <app>"}},
		{[]string{"backup", "--tag=v2"}, []string{"hl backup --tag was removed"}},
	} {
		r := f.hl(c.args...)
		if r.code != 2 {
			t.Errorf("%v: want exit 2: %s", c.args, r)
		}
		contains(t, strings.Join(c.args, " "), r.errOut, c.want...)
		lacks(t, strings.Join(c.args, " "), r.errOut, "docker compose run")
	}
	if r := f.hl("backup", "--nope"); r.code != 2 || !strings.Contains(r.errOut, "unknown flag: --nope") {
		t.Errorf("an unknown flag: %s", r)
	}
}

func TestAddAndCheckRefuseReservedNames(t *testing.T) {
	fakeDocker(t, oneService)
	home, appDir := homelab(t, "version: 2\napps:\n  proxy: {path: ~/code/my-app}\n")
	if out, err := run(t, "", "status"); err == nil || !strings.Contains(err.Error(), "apps.proxy: app name \"proxy\" is reserved") {
		t.Errorf("status: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(home, config.FileName), []byte("version: 2\napps: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, "", "add", appDir, "name=proxy"); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("add --name proxy: %v\n%s", err, out)
	}
}

// Parallel `hl set`s on one homelab each keep their change: hl.yml's
// read-modify-write is under the homelab's lock.
func TestParallelSetKeepsEveryChange(t *testing.T) {
	f := newFake(t)
	a := f.app("a", webModel2)
	lab := f.lab("lab", "apps:\n  a: {path: '"+a+"'}\n")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	hl := filepath.Join(f.bin, "hl")
	if err := os.Symlink(exe, hl); err != nil {
		t.Skip("needs symlinks:", err)
	}
	const n = 12
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func(i int) {
			out, err := exec.Command(hl, "set", "a", fmt.Sprintf("env.K%d=v%d", i, i)).CombinedOutput()
			if err != nil {
				err = fmt.Errorf("%v: %s", err, out)
			}
			errs <- err
		}(i)
	}
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	cfg, err := config.Load(lab)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(cfg.Apps["a"].Env); got != n {
		t.Errorf("%d of %d keys kept: %v", got, n, cfg.Apps["a"].Env)
	}
}
