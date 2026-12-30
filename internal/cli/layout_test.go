package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/config"
)

// write makes a file and the folders above it.
func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode().Perm()
}

// oldLayoutLab is backupLab with notes in the layout before apps/, and a .env in its folder.
func oldLayoutLab(t *testing.T, containers ...string) (f *fake, lab string) {
	if containers == nil {
		containers = []string{}
	}
	f, lab = backupLab(t, containers...)
	write(t, filepath.Join(lab, "data", "notes", "pgdata", "PG_VERSION"), "17")
	write(t, filepath.Join(lab, "data", "notes", "backups", newest), "archive")
	write(t, filepath.Join(lab, "generated", "notes", "builds.json"), "{}")
	write(t, filepath.Join(lab, ".gitignore"), "data/*/*\n/generated/\n")
	write(t, filepath.Join(f.home, "my code", "notes", ".env"), "DB_PASSWORD=hunter2\n")
	return f, lab
}

// An app with data in data/<app> works on from there until hl init moves it.
func TestOldLayoutKeepsWorking(t *testing.T) {
	f, lab := oldLayoutLab(t)
	f.must("up", "notes")
	ups := f.find("--project-name hl-notes ", "up --detach")
	if len(ups) != 1 || ups[0].Env["HL_DATA"] != filepath.Join(lab, "data", "notes") ||
		ups[0].Env["BACKUP_LOCATION"] != filepath.Join(lab, "data", "notes", "backups") ||
		!strings.Contains(ups[0].String(), filepath.Join(lab, "generated", "notes", "override.yml")) {
		t.Errorf("up: %v", ups)
	}
	if exists(filepath.Join(lab, "apps", "notes")) {
		t.Error("made apps/notes")
	}
	lacks(t, "hl.yml", f.read(filepath.Join(lab, config.FileName)), "version")
	contains(t, "doctor", f.hl("doctor").out, "notes's data is in data/notes, the old place", "hl down notes, then hl init")
}

func TestInitMovesToAppFolders(t *testing.T) {
	f, lab := oldLayoutLab(t)
	appEnv := filepath.Join(f.home, "my code", "notes", ".env")

	// Without --yes and a terminal: the plan, and nothing changes.
	r := f.hl("init", lab)
	contains(t, "plan", r.out, "move data/notes to apps/notes/data (backups to apps/notes/backups)", "+ rules for apps/", "env file", "apps/notes/.env")
	if r.code == 0 || exists(filepath.Join(lab, "apps")) || !exists(filepath.Join(lab, "data", "notes", "pgdata")) {
		t.Fatalf("a dry run changed something: %s", r)
	}

	r = f.must("init", lab, "--yes")
	contains(t, "init", r.out, "moved data/notes to apps/notes", "copied notes's .env to apps/notes/.env")
	contains(t, "init", r.errOut, "git commits these files", "apps/notes/.env - keep the repository private")
	lacks(t, "init", r.out+r.errOut, "hunter2")
	home := filepath.Join(lab, "apps", "notes")
	for _, p := range []string{"data/pgdata/PG_VERSION", "backups/" + newest, "generated/builds.json", ".env"} {
		if !exists(filepath.Join(home, p)) {
			t.Errorf("apps/notes/%s is missing", p)
		}
	}
	if exists(filepath.Join(lab, "data", "notes")) || exists(filepath.Join(home, "data", "backups")) {
		t.Error("the old folders are still there")
	}
	if m := mode(t, filepath.Join(home, ".env")); m != 0o600 {
		t.Errorf(".env is %v", m)
	}
	if f.read(appEnv) != "DB_PASSWORD=hunter2\n" {
		t.Error("the app's own .env changed")
	}

	// Once only: a later change of either file is not copied over the other.
	write(t, appEnv, "DB_PASSWORD=other\n")
	contains(t, "again", f.must("init", lab, "--yes").out, "nothing to change")
	if got := f.read(filepath.Join(home, ".env")); got != "DB_PASSWORD=hunter2\n" {
		t.Errorf(".env overwritten: %q", got)
	}

	f.reset()
	// An older hl would start the apps on empty folders in data/: hl.yml's version stops it.
	contains(t, "hl.yml", f.read(filepath.Join(lab, config.FileName)), "version: 2\n")
	f.must("up", "notes")
	ups := f.find("--project-name hl-notes ", "up --detach")
	if len(ups) != 1 || !strings.Contains(ups[0].String(), "--env-file "+filepath.Join(home, ".env")) ||
		strings.Contains(ups[0].String(), "--env-file "+appEnv) || ups[0].Env["BACKUP_LOCATION"] != filepath.Join(home, "backups") {
		t.Errorf("up: %v", ups)
	}
}

// An empty backups folder where the archives go is no reason to stop.
func TestInitMovesOverEmptyBackups(t *testing.T) {
	f, lab := oldLayoutLab(t)
	backups := filepath.Join(lab, "apps", "notes", "backups")
	if err := os.MkdirAll(backups, 0o755); err != nil {
		t.Fatal(err)
	}
	f.must("init", lab, "--yes")
	if !exists(filepath.Join(backups, newest)) || !exists(filepath.Join(lab, "apps", "notes", "data", "pgdata", "PG_VERSION")) {
		t.Error("not moved")
	}
}

// Docker's volumes still point at the folder that moved: init removes them, not an ordinary one.
func TestInitRemovesOldVolumes(t *testing.T) {
	f, lab := oldLayoutLab(t)
	f.on(rule{Match: []string{"volume ls", "label=com.docker.compose.project=hl-notes"}, Stdout: "hl-notes_pgdata\tpgdata\nhl-notes_cache\tcache\n"})
	f.on(rule{Match: []string{"volume inspect"}, Stdout: "hl-notes_pgdata\t" + filepath.Join(lab, "data", "notes", "pgdata") + "\tlocal none bind\nhl-notes_cache\t\tlocal  \n"})
	f.hl("init", lab) // only the plan
	f.must("up", "notes")
	if rm := f.find("volume rm"); len(rm) != 0 {
		t.Fatalf("removed before the move: %v", rm)
	}
	contains(t, "init", f.must("init", lab, "--yes").out, "removed Docker volume hl-notes_pgdata")
	if rm := f.find("volume rm"); len(rm) != 1 || rm[0].String() != "docker volume rm hl-notes_pgdata" {
		t.Errorf("want only pgdata removed: %v", rm)
	}
	if !exists(filepath.Join(lab, "apps", "notes", "data", "pgdata", "PG_VERSION")) {
		t.Error("the data is gone")
	}
}

// Apps that can't be moved safely stay, and the plan says why.
func TestInitLeavesDataInPlace(t *testing.T) {
	for _, c := range []struct {
		name       string
		containers []string
		set        func(t *testing.T, f *fake, lab string)
		want       string
	}{
		{"has containers", []string{ctr("hl-notes", "db", "exited", "Exited (0)", "")}, nil, "it has containers: hl down notes"},
		{"both layouts", nil, func(t *testing.T, _ *fake, lab string) {
			write(t, filepath.Join(lab, "apps", "notes", "data", "x"), "")
		}, "apps/notes/data exists too"},
		{"backups in both", nil, func(t *testing.T, _ *fake, lab string) {
			write(t, filepath.Join(lab, "apps", "notes", "backups", "x"), "")
		}, "apps/notes/backups has files already"},
		{"path in hl.yml", nil, func(_ *testing.T, f *fake, lab string) {
			f.must("set", "notes", "env.FILES="+filepath.Join(lab, "data", "notes", "files"))
		}, "env.FILES in hl.yml names its folder: use ${HL_DATA}"},
		{"path in .env", nil, func(t *testing.T, f *fake, _ string) {
			write(t, filepath.Join(f.home, "my code", "notes", ".env"), "FILES=../../lab/data/notes/files\n")
		}, "names its folder lab/data/notes"},
		{"not writable", nil, func(t *testing.T, _ *fake, lab string) {
			if os.Getuid() == 0 {
				t.Skip("root may write anywhere")
			}
			dir := filepath.Join(lab, "data", "notes")
			if err := os.Chmod(dir, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
		}, "sudo chown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, lab := oldLayoutLab(t, c.containers...)
			if c.set != nil {
				c.set(t, f, lab)
			}
			r := f.must("init", lab, "--yes")
			contains(t, "plan", r.out, "data/notes stays: ", c.want)
			if c.containers != nil {
				contains(t, "next step", r.out, "next: to move notes to apps/, hl down notes, then hl init, then hl up")
			}
			if exists(filepath.Join(lab, "apps", "notes", ".env")) {
				t.Error("copied its .env without moving it")
			}
			if !exists(filepath.Join(lab, "data", "notes", "pgdata", "PG_VERSION")) || !exists(filepath.Join(lab, "data", "notes", "backups", newest)) {
				t.Error("moved")
			}
		})
	}
}

// A database's folder is another user's, and closed: it moves along unread.
func TestInitMovesUnreadableFolders(t *testing.T) {
	f, lab := oldLayoutLab(t)
	if err := os.Chmod(filepath.Join(lab, "data", "notes", "pgdata"), 0); err != nil {
		t.Fatal(err)
	}
	f.must("init", lab, "--yes")
	pg := filepath.Join(lab, "apps", "notes", "data", "pgdata")
	if m := mode(t, pg); m != 0 {
		t.Errorf("mode %v", m)
	}
	_ = os.Chmod(pg, 0o755)
	if !exists(filepath.Join(pg, "PG_VERSION")) {
		t.Error("its files are gone")
	}
}

// An app cloned into the homelab's apps/ is never written to, and its .env not made visible to git.
func TestAppInsideAppsFolder(t *testing.T) {
	f := newFake(t)
	app := f.app("blog", staticModel)
	lab := f.lab("lab", "apps:\n  blog: {path: apps/blog, port: 80, service: web}\n")
	inside := filepath.Join(lab, "apps", "blog")
	if err := os.MkdirAll(filepath.Dir(inside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(app, inside); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(inside, ".env"), "A=1\n")
	write(t, filepath.Join(lab, ".gitignore"), ".env\n")
	before, _ := os.ReadDir(inside)
	f.must("init", lab, "--yes")
	f.must("up")
	if after, _ := os.ReadDir(inside); len(after) != len(before) {
		t.Errorf("the app's folder changed: %v", after)
	}
	if got := f.read(filepath.Join(lab, ".gitignore")); got != ".env\n" {
		t.Errorf(".gitignore: %q", got)
	}
	if r := f.hl("set", "blog", "--secret", "A"); r.code != 1 {
		t.Errorf("wrote a secret into the app's folder: %s", r)
	}
	if !exists(filepath.Join(lab, "generated", "blog", "override.yml")) {
		t.Error("its generated files aren't in the old place")
	}
}

// hl add copies the app's .env.
func TestAddImportsEnv(t *testing.T) {
	f := newFake(t)
	app := f.app("blog", staticModel)
	write(t, filepath.Join(app, ".env"), "TOKEN=hunter2\n")
	lab := f.lab("lab", "apps: {}\n")
	r := f.must("add", app)
	contains(t, "add", r.out, "copied blog's .env to apps/blog/.env")
	lacks(t, "add", r.out+r.errOut, "hunter2")
	env := filepath.Join(lab, "apps", "blog", ".env")
	if f.read(env) != "TOKEN=hunter2\n" || mode(t, env) != 0o600 {
		t.Errorf("%q %v", f.read(env), mode(t, env))
	}
	// git clone gives the file the usual permissions; hl closes it again.
	if err := os.Chmod(env, 0o644); err != nil {
		t.Fatal(err)
	}
	f.must("up", "blog")
	contains(t, "hl.yml", f.read(filepath.Join(lab, config.FileName)), "version: 2\n")
	if m := mode(t, env); m != 0o600 {
		t.Errorf(".env is %v after hl up", m)
	}
}

// Services with `env_file: .env` get the homelab's .env; their other env files stay.
func TestEnvFileServices(t *testing.T) {
	f := newFake(t)
	app := f.app("blog", staticModel)
	compose, _ := filepath.Glob(filepath.Join(app, "*.y*ml"))
	if len(compose) != 1 {
		t.Fatal(compose)
	}
	write(t, compose[0], f.read(compose[0])+"\n# env_file: .env\n")
	lab := f.lab("lab", "apps:\n  blog: {path: '"+app+"', port: 80, service: web}\n")
	write(t, filepath.Join(lab, "apps", "blog", ".env"), "TOKEN=hunter2\n")
	f.on(rule{Match: []string{"--no-env-resolution"}, Stdout: `{"services":{"web":{"env_file":[{"path":"` + filepath.Join(app, "other.env") +
		`"},{"path":"` + filepath.Join(app, ".env") + `","required":false}]},"db":{}}}`})
	f.must("up", "blog")
	file := filepath.Join(lab, "apps", "blog", "generated", "env-files.yml")
	contains(t, "override", f.read(file), "'web':\n    env_file: !override\n      - path: '"+filepath.Join(app, "other.env")+"'\n      - path: '"+
		filepath.Join(lab, "apps", "blog", ".env")+"'\n        required: false\n")
	lacks(t, "override", f.read(file), "db", "hunter2")
	if ups := f.find("up --detach", "--file "+file); len(ups) != 1 {
		t.Errorf("up doesn't use it: %v", f.find("up --detach"))
	}

	// In the old layout it is in generated/blog, which is still hl's own folder after that.
	for _, d := range []string{"data", "generated"} {
		if err := os.RemoveAll(filepath.Join(lab, "apps", "blog", d)); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(lab, "data", "blog", "db", "x"), "")
	f.must("up", "blog")
	f.must("up", "blog")
	if !exists(filepath.Join(lab, "generated", "blog", "env-files.yml")) {
		t.Error("no env-files.yml in the old layout")
	}
}

func TestSecrets(t *testing.T) {
	f, lab := backupLab(t)
	env := filepath.Join(lab, "apps", "notes", ".env")
	yml := f.read(filepath.Join(lab, config.FileName))
	write(t, filepath.Join(f.home, "my code", "notes", ".env"), "# mine\nexport OLD=x\nPEM=\"-----\nabc=def\n-----\"\nLAST=1\n")

	r := f.hlInput("hunter2\n", "set", "notes", "--secret", "DB_PASSWORD")
	if r.code != 0 {
		t.Fatal(r)
	}
	contains(t, "set", r.out, "set DB_PASSWORD in apps/notes/.env", "apply it: hl up notes")
	want := "# mine\nexport OLD=x\nPEM=\"-----\nabc=def\n-----\"\nLAST=1\nDB_PASSWORD=hunter2\n"
	if got := f.read(env); got != want || mode(t, env) != 0o600 {
		t.Errorf("%q %v", got, mode(t, env))
	}
	r2 := f.must("status", "notes")
	contains(t, "names", r2.out, "DB_PASSWORD, LAST, OLD, PEM")
	lacks(t, "output", r.out+r.errOut+r2.out+r2.errOut, "hunter2", "abc")

	// Replaced in place, a value over several lines whole, and removed.
	f.hlInput("a $b \"c\" \\\n", "set", "notes", "--secret", "PEM")
	contains(t, "replaced", f.read(env), "OLD=x\nPEM=\"a \\$b \\\"c\\\" \\\\\"\nLAST=1\n")
	contains(t, "removed", f.must("set", "notes", "--secret", "DB_PASSWORD=", "--secret", "OLD=").out, "removed DB_PASSWORD", "removed OLD")
	lacks(t, "removed", f.read(env), "DB_PASSWORD", "OLD", "hunter2")

	// A value on the command line is refused, not repeated and not written.
	for _, args := range [][]string{
		{"set", "notes", "--secret", "X=hunter3"}, {"set", "notes", "--secret", "hunter3!"},
		{"set", "notes", "port=1", "--secret", "X"}, {"set", "proxy", "--secret", "X"}, {"set", "nope", "--secret", "X"},
	} {
		if r := f.hl(args...); r.code != 2 || strings.Contains(r.out+r.errOut, "hunter3") {
			t.Errorf("%v: %s", args, r)
		}
	}
	// A variable hl.yml sets too.
	contains(t, "override", f.hlInput("x\n", "set", "notes", "--secret", "BACKUP_LOCATION").errOut, "hl gives BACKUP_LOCATION a value of its own (shared env)")
	if got := f.read(filepath.Join(lab, config.FileName)); got != yml {
		t.Errorf("hl.yml changed:\n%s", got)
	}
}

// hl up adds the .gitignore rules before it makes apps/<app>, and stops when it can't.
func TestUpIgnoresAppsFirst(t *testing.T) {
	f, lab := backupLab(t)
	gi := filepath.Join(lab, ".gitignore")
	if err := os.Mkdir(gi, 0o755); err != nil { // unreadable as a file
		t.Fatal(err)
	}
	r := f.hl("up", "notes")
	contains(t, "up", r.errOut, "adding the rules for apps/ to the homelab's .gitignore")
	if r.code == 0 || exists(filepath.Join(lab, "apps", "notes")) || len(f.find("--project-name hl-notes ", "up --detach")) > 0 {
		t.Errorf("went on without the rules: %s", r)
	}
	if err := os.Remove(gi); err != nil {
		t.Fatal(err)
	}
	write(t, gi, "mine\n")
	f.must("up", "notes")
	got := f.read(gi)
	contains(t, ".gitignore", got, "mine\n", "\n/apps/*/data/\n", "\n/apps/*/generated/\n")
	f.must("up", "notes")
	if f.read(gi) != got {
		t.Errorf("added twice:\n%s", f.read(gi))
	}
}

// With app folders of the user's own in apps/, only the apps whose folder is hl's get rules.
func TestIgnoreRulesPerApp(t *testing.T) {
	f, lab := backupLab(t)
	yml := filepath.Join(lab, config.FileName)
	write(t, filepath.Join(lab, "apps", "blog", "compose.yml"), "services: {}\n")
	write(t, filepath.Join(lab, "apps", "blog", "model.json"), staticModel)
	write(t, yml, f.read(yml)+"  blog: {path: apps/blog, port: 80, service: web}\n")
	gi := filepath.Join(lab, ".gitignore")
	write(t, gi, "mine\n")
	f.must("up", "notes")
	got := f.read(gi)
	contains(t, ".gitignore", got, "\n/apps/notes/data/\n", "\n/apps/notes/generated/\n", "\n!/apps/notes/backups/*.tar.gz\n", "\n/apps/static/data/\n")
	lacks(t, ".gitignore", got, "/apps/*", "blog")
	f.must("up")
	if f.read(gi) != got {
		t.Errorf("added twice:\n%s", f.read(gi))
	}

	// A new name gets its rules too.
	f.must("set", "static", "name=site")
	contains(t, ".gitignore", f.read(gi), "\n/apps/site/data/\n")
}

// hl says that git commits the .env it writes a secret to, unless the user's own rule, which
// stays in force, ignores it.
func TestSecretCommitWarning(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	const warning = "git commits these files, passwords in them included: apps/notes/.env - keep the repository private"
	for _, c := range []struct {
		rules string
		warns bool
	}{{"mine\n", true}, {".env\n", false}, {"/apps/*/.env\n", false}} {
		f, lab := backupLab(t)
		if err := os.Remove(filepath.Join(f.bin, "git")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(git, filepath.Join(f.bin, "git")); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(git, "init", "-q", lab).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		write(t, filepath.Join(lab, ".gitignore"), c.rules)
		r := f.hlInput("hunter2\n", "set", "notes", "--secret", "DB_PASSWORD")
		if r.code != 0 || strings.Contains(r.errOut, warning) != c.warns {
			t.Errorf("%q: %s", c.rules, r)
		}
		contains(t, ".gitignore", f.read(filepath.Join(lab, ".gitignore")), c.rules, "/apps/*/data/")
		// Removing one writes no secret.
		lacks(t, "remove", f.must("set", "notes", "--secret", "DB_PASSWORD=").errOut, "git commits")
	}
}
