package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/DeM-Conve/project__hl/internal/config"
)

// Made-up apps: notes follows the backup contract (a web service, a database and a backup
// service that stops the web service during a restore); static has no backup service.
const (
	notesModel = `{"services":{"web":{"ports":[{"target":80}],"depends_on":{"db":{}}},"db":{},` +
		`"backup":{"labels":{"backup.contract":"1","backup.stop":"web"}}}}`
	staticModel = `{"services":{"web":{"ports":[{"target":80}]}}}`
)

const (
	runBackupArgs = "run --rm --no-deps -T backup backup"
	newest        = "notes-20261123-030000.tar.gz"
	older         = "notes-v2-20261122-030000.tar.gz"
)

// backupLab is a homelab with notes and static; Docker lists these containers (default: notes
// running and healthy). Backups are configured, at the default's place.
func backupLab(t *testing.T, containers ...string) (f *fake, lab string) {
	t.Helper()
	f = newFake(t)
	notes := f.app("notes", notesModel)
	static := f.app("static", staticModel)
	lab = f.lab("lab", "env: {BACKUP_LOCATION: '${HL_DATA}/backups'}\napps:\n  notes: {path: '"+notes+"'}\n  static: {path: '"+static+"'}\n")
	if containers == nil {
		backupContainers(f, lab)
	} else {
		f.containers(containers...)
	}
	return f, lab
}

// backupContainers makes Docker list notes running and healthy.
func backupContainers(f *fake, lab string) {
	override := filepath.Join(config.StateRoot(lab), "apps", "notes", "override.yml")
	f.containers(ctr("hl-notes", "web", "running", "Up 1 minute (healthy)", override),
		ctr("hl-notes", "db", "running", "Up 1 minute", override))
}

// hlInput runs hl with in as its stdin, on a terminal.
func (f *fake) hlInput(in string, args ...string) result {
	f.t.Helper()
	old := stdinTerminal
	stdinTerminal = func(io.Reader) bool { return true }
	defer func() { stdinTerminal = old }()
	var out, errOut bytes.Buffer
	stdin, stdout, stderr = strings.NewReader(in), &out, &errOut
	code := runCLI(context.Background(), args)
	return result{code, out.String(), errOut.String()}
}

func TestBackupAll(t *testing.T) {
	f, lab := backupLab(t)
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: "progress on stdout is allowed\n" + newest + "\n", Stderr: "dumping the database\n"})
	r := f.must("backup")
	contains(t, "backup", r.out, "==> notes", newest, "backed up: notes", "skipped, no backup contract: static")
	contains(t, "backup's messages", r.errOut, "dumping the database")
	creates := f.find(runBackupArgs + " create")
	if len(creates) != 1 {
		t.Fatalf("want one backup create: %v", creates)
	}
	contains(t, "create", creates[0].String(), "--project-name hl-notes",
		"--file "+filepath.Join(config.StateRoot(lab), "apps", "notes", "override.yml"))
	if creates[0].Env["HL_DATA"] != filepath.Join(lab, "apps", "notes", "data") {
		t.Errorf("not run with the app's env: %v", creates[0].Env)
	}
	// An app without the contract is only read: nothing is generated for it.
	if _, err := os.Stat(filepath.Join(config.StateRoot(lab), "apps", "static")); err == nil {
		t.Errorf("hl backup prepared an app without the contract")
	}
}

func TestBackupRefusals(t *testing.T) {
	f, _ := backupLab(t)
	for _, args := range [][]string{
		{"backup", "--tag", "x"}, // gone: the app's own backup create --tag makes one
		{"backup", "--list", "notes"},
		{"restore"},
		{"restore", "notes", "latest", "static"},
		{"backup", "nope"},
		{"backup", "proxy"},
		{"restore", "nope"},
		{"restore", "nope", "latest", "--yes"},
	} {
		if r := f.hl(args...); r.code != 2 {
			t.Errorf("hl %v: want a usage error: %s", args, r)
		}
	}
	if runs := f.find("run --rm"); len(runs) > 0 {
		t.Errorf("usage errors ran the backup: %v", runs)
	}

	// An app named on the command line without the contract fails, with the way out.
	r := f.hl("backup", "static")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "no contract", r.errOut, "static has no backup contract", "backup.contract=1", "hint:", "backup-contract.md")
	if r := f.hl("restore", "static", "latest", "--yes"); r.code != 1 || !strings.Contains(r.errOut, "no backup contract") {
		t.Errorf("restore without the contract: %s", r)
	}

	// A failing backup create fails hl backup.
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stderr: "database unreachable\n", Exit: 1})
	r = f.hl("backup")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "failed backup", r.errOut, "notes: backup failed", "database unreachable")
}

func TestBackupOnlyNonContractApps(t *testing.T) {
	f := newFake(t)
	f.lab("lab", "apps:\n  static: {path: '"+f.app("static", staticModel)+"'}\n")
	r := f.hl("backup")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "nothing to back up", r.errOut, "no app follows the backup contract")
}

func TestBackupNewerContract(t *testing.T) {
	f := newFake(t)
	f.lab("lab", "apps:\n  notes: {path: '"+f.app("notes", strings.Replace(notesModel, `"backup.contract":"1"`, `"backup.contract":"2"`, 1))+"'}\n")
	r := f.hl("backup")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "version", r.errOut, `contract version "2"`, "hl update")
	lacks(t, "hint", r.errOut, "docker compose run") // it would act on another project than hl's
	if runs := f.find("run --rm"); len(runs) > 0 {
		t.Errorf("ran a contract hl doesn't know: %v", runs)
	}
}

func TestBackupList(t *testing.T) {
	f, _ := backupLab(t)
	r := f.must("restore", "notes")
	contains(t, "empty list", r.out, "notes has no backups yet")

	f.on(rule{Match: []string{runBackupArgs + " list"},
		Stdout: newest + "\t1532000\t2026-11-23T03:00:00+00:00\t\n" + older + "\t812\t2026-11-22T03:00:00+00:00\tv2\n"})
	r = f.must("restore", "notes")
	contains(t, "list", r.out, "NAME", "SIZE", "CREATED", "TAG", newest, "1.5 MB", older, "812 B", "v2")
	if strings.Index(r.out, newest) > strings.Index(r.out, older) {
		t.Errorf("not in the backup's order:\n%s", r.out)
	}
}

func TestRestore(t *testing.T) {
	f, _ := backupLab(t)
	// latest skips a newer safety backup: going back to one is a choice made by name.
	f.on(rule{Match: []string{runBackupArgs + " list"}, Stdout: "notes-pre-restore-20261123-035000.tar.gz\t10\t2026-11-23T03:50:00+00:00\tpre-restore\n" +
		newest + "\t10\t2026-11-23T03:00:00+00:00\t\n" + older + "\t10\t2026-11-22T03:00:00+00:00\tv2\n"})
	f.on(rule{Match: []string{runBackupArgs + " restore"}, Stdout: "notes-pre-restore-20261123-040000.tar.gz\n"})

	r := f.must("restore", "notes", "latest", "--yes")
	contains(t, "restore", r.out, "verifying "+newest, "restored notes from "+newest, "notes-pre-restore-20261123-040000.tar.gz")
	var steps []string
	for _, c := range f.find("--project-name hl-notes") {
		s := c.String()
		for _, step := range []string{" list", " verify " + newest, "stop web", " restore " + newest, "start web"} {
			if strings.HasSuffix(s, step) {
				steps = append(steps, strings.TrimSpace(step))
			}
		}
	}
	want := []string{"list", "verify " + newest, "stop web", "restore " + newest, "start web"}
	if strings.Join(steps, "|") != strings.Join(want, "|") {
		t.Errorf("steps:\n got %q\nwant %q", steps, want)
	}
	if stops := f.find("stop"); len(stops) != 1 || !strings.HasSuffix(stops[0].String(), " stop web") {
		t.Errorf("only the backup.stop services stop, the database stays up: %v", stops)
	}

	// A named backup isn't looked up in the list.
	f.reset()
	f.must("restore", "notes", older, "--yes")
	if len(f.find(runBackupArgs+" list")) != 0 || len(f.find(runBackupArgs+" restore "+older)) != 1 {
		t.Errorf("restore by name: %v", f.calls())
	}
}

func TestRestoreAsks(t *testing.T) {
	f, _ := backupLab(t)

	// No terminal and no --yes: refused before anything runs.
	r := f.hl("restore", "notes", older)
	if r.code != 1 {
		t.Fatalf("want a refusal: %s", r)
	}
	contains(t, "no terminal", r.errOut, "not a terminal", "nothing changed", "--yes")
	if runs := f.find("run --rm"); len(runs) > 0 {
		t.Errorf("ran without asking: %v", runs)
	}

	// No (and Enter, the default) leaves it as it was, after the verify.
	for _, answer := range []string{"n\n", "\n"} {
		f.reset()
		r = f.hlInput(answer, "restore", "notes", older)
		if r.code != 0 {
			t.Fatalf("answer %q: %s", answer, r)
		}
		contains(t, "answer no", r.out, "Replace notes's data with "+older, "stops web", "nothing changed")
		if len(f.find(runBackupArgs+" verify "+older)) != 1 || len(f.find("stop")) > 0 || len(f.find(runBackupArgs+" restore")) > 0 {
			t.Errorf("answer %q: %v", answer, f.calls())
		}
	}

	// Yes restores.
	f.reset()
	if r = f.hlInput("y\n", "restore", "notes", older); r.code != 0 || len(f.find(runBackupArgs+" restore "+older)) != 1 {
		t.Errorf("answer yes: %s", r)
	}
}

func TestRestoreFailures(t *testing.T) {
	f, _ := backupLab(t)

	// A bad archive: nothing stops.
	f.on(rule{Match: []string{runBackupArgs + " verify bad.tar.gz"}, Stderr: "checksum mismatch\n", Exit: 3})
	r := f.hl("restore", "notes", "bad.tar.gz", "--yes")
	if r.code != 3 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "verify failed", r.errOut, "bad.tar.gz failed verification; nothing changed", "checksum mismatch")
	if len(f.find("stop")) > 0 {
		t.Errorf("stopped services for a bad archive: %v", f.calls())
	}

	// latest without backups, or with only safety backups.
	r = f.hl("restore", "notes", "latest", "--yes")
	if r.code != 1 || !strings.Contains(r.errOut, "notes has no backups") {
		t.Errorf("latest without backups: %s", r)
	}
	f.on(rule{Match: []string{runBackupArgs + " list"}, Stdout: "notes-pre-restore-20261123-035000.tar.gz\t10\tx\tpre-restore\n"})
	f.reset()
	r = f.hl("restore", "notes", "latest", "--yes")
	if r.code != 1 || !strings.Contains(r.errOut, "other than pre-restore") || len(f.find(runBackupArgs+" verify")) != 0 {
		t.Errorf("latest with only a safety backup: %s", r)
	}

	// A rolled-back restore still starts the services again.
	f.reset()
	f.on(rule{Match: []string{runBackupArgs + " restore " + older}, Stderr: "restore failed, rolling back\n", Exit: 4})
	r = f.hl("restore", "notes", older, "--yes")
	if r.code != 4 {
		t.Fatalf("want exit 4: %s", r)
	}
	contains(t, "rolled back", r.errOut, "rolled back; the old data is in place")
	if len(f.find("start web")) != 1 {
		t.Errorf("services not started again after a failed restore: %v", f.calls())
	}

	// The restore's own verify failing also passes 3 on.
	f.reset()
	f.on(rule{Match: []string{runBackupArgs + " restore third.tar.gz"}, Exit: 3})
	if r = f.hl("restore", "notes", "third.tar.gz", "--yes"); r.code != 3 || len(f.find("start web")) != 1 {
		t.Errorf("verify failed inside restore: %s", r)
	}

	// Any other failure: started again too, exit 1, and the safety backup is named.
	f.reset()
	f.on(rule{Match: []string{runBackupArgs + " restore other.tar.gz"}, Exit: 1})
	r = f.hl("restore", "notes", "other.tar.gz", "--yes")
	contains(t, "failed restore", r.errOut, "the restore failed", "pre-restore")
	if r.code != 1 || len(f.find("start web")) != 1 {
		t.Errorf("other failure: %s", r)
	}
}

func TestRestoreNeedsRunningApp(t *testing.T) {
	f, _ := backupLab(t, ctr("other-project", "web", "running", "Up", "")) // nothing of notes runs
	r := f.hl("restore", "notes", older, "--yes")
	if r.code != 1 {
		t.Fatalf("want a refusal: %s", r)
	}
	contains(t, "not running", r.errOut, "notes isn't running", "hl up notes")
	if runs := f.find("run --rm"); len(runs) > 0 {
		t.Errorf("ran against a stopped app: %v", runs)
	}
}

func TestRestoreWaitsForHealth(t *testing.T) {
	f, _ := backupLab(t, ctr("hl-notes", "web", "running", "Up 2 seconds (unhealthy)", ""), ctr("hl-notes", "db", "running", "Up 1 minute", ""))
	waitTimeout = 0
	r := f.hl("restore", "notes", older, "--yes")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "unhealthy", r.errOut, "notes: not running and healthy: web")
	if len(f.find("logs", "web")) != 1 {
		t.Errorf("no logs of the unhealthy service: %v", f.calls())
	}
}

func TestRestoreBadStopLabel(t *testing.T) {
	f := newFake(t)
	f.lab("lab", configured+"apps:\n  notes: {path: '"+f.app("notes", strings.Replace(notesModel, `"backup.stop":"web"`, `"backup.stop":"web,worker"`, 1))+"'}\n")
	r := f.hl("restore", "notes", older, "--yes")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "bad label", r.errOut, `backup.stop label names "worker"`)

	f.lab("lab2", configured+"apps:\n  notes: {path: '"+f.app("notes2", strings.Replace(notesModel, `,"backup.stop":"web"`, ``, 1))+"'}\n")
	r = f.hl("restore", "notes", older, "--yes")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "no label", r.errOut, "has no backup.stop label")
}

// No database, or one too damaged to back up: the restore takes no safety backup and prints
// nothing on stdout - not an error, and hl doesn't claim there was no data.
func TestRestoreWithoutSafetyBackup(t *testing.T) {
	f, _ := backupLab(t)
	f.on(rule{Match: []string{runBackupArgs + " restore"}, Stderr: "the current database is damaged; kept as notes_damaged\n"})
	r := f.must("restore", "notes", older, "--yes")
	contains(t, "restore without data", r.out, "restored notes from "+older, "no safety backup: there was no database yet, or it was too damaged to back up and was kept aside")
	contains(t, "the app's messages", r.errOut, "kept as notes_damaged")
	lacks(t, "restore without data", r.out, "the data from before is in", "there was no data before")
}

// configured is the hl.yml line that lets hl back up and restore.
const configured = "env: {BACKUP_LOCATION: '${HL_DATA}/backups'}\n"

// A plain docker compose command in the app's folder acts on another project than hl-<app>, so
// the help doesn't suggest one.
func TestBackupHelpNamesNoComposeCommand(t *testing.T) {
	f, _ := backupLab(t)
	for _, c := range []string{"backup", "restore"} {
		lacks(t, c+" --help", f.must(c, "--help").out, "docker compose run")
	}
}

// BACKUP_LOCATION: hl's default puts archives in data/<app>/backups; a homelab-wide value (with
// ${HL_APP}) wins over it, and an app's own value wins over that. hl creates the folder as the
// user wherever it points, but outside data/ only the last folder, under one that exists.
func TestBackupLocation(t *testing.T) {
	f, lab := backupLab(t)
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: newest + "\n"})
	location := func() string {
		t.Helper()
		cs := f.find(runBackupArgs + " create")
		if len(cs) == 0 {
			t.Fatalf("no backup create: %v", f.calls())
		}
		return cs[len(cs)-1].Env["BACKUP_LOCATION"]
	}
	isDir := func(d string) bool { st, err := os.Stat(d); return err == nil && st.IsDir() }

	// Unset: the app still gets hl's default (its backup service needs a folder to mount), written nowhere.
	f.must("set", "env.BACKUP_LOCATION=")
	f.must("up", "notes")
	if want := filepath.Join(lab, "apps", "notes", "backups"); !isDir(want) {
		t.Errorf("default folder not made: %s", want)
	}
	if strings.Contains(f.read(filepath.Join(lab, "hl.yml")), "BACKUP_LOCATION") {
		t.Errorf("the default was written to hl.yml")
	}
	if r := f.must("status", "notes"); !strings.Contains(r.out, "BACKUP_LOCATION="+filepath.Join(lab, "apps", "notes", "backups")+"  hl default: ${HL_BACKUPS}") {
		t.Errorf("show doesn't say where the default comes from:\n%s", r.out)
	}

	// Homelab-wide, on a "drive" that is there: hl makes <drive>/notes.
	drive := filepath.Join(f.home, "drive")
	if err := os.Mkdir(drive, 0o755); err != nil {
		t.Fatal(err)
	}
	f.must("set", "env.BACKUP_LOCATION="+drive+"/${HL_APP}")
	r := f.must("backup", "notes")
	if got := location(); got != filepath.Join(drive, "notes") || !isDir(got) {
		t.Errorf("homelab-wide: BACKUP_LOCATION = %q (folder made: %v)", got, isDir(got))
	}
	lacks(t, "backup", r.errOut, "warning")

	// The app's own value wins over the homelab's.
	own := filepath.Join(drive, "own")
	f.must("set", "notes", "env.BACKUP_LOCATION="+own)
	f.must("backup", "notes")
	if got := location(); got != own || !isDir(own) {
		t.Errorf("app env: BACKUP_LOCATION = %q, want %q", got, own)
	}
	f.must("set", "notes", "env.BACKUP_LOCATION=")

	// A drive that isn't mounted: a warning, and no folder made on this disk.
	gone := filepath.Join(f.home, "unmounted")
	f.must("set", "env.BACKUP_LOCATION="+gone+"/${HL_APP}")
	r = f.hl("backup", "notes")
	contains(t, "unmounted", r.errOut, "warning: backup folder "+filepath.Join(gone, "notes")+" can't be created (drive not mounted?); backups for notes will fail")
	if isDir(gone) {
		t.Errorf("made the folder of a drive that isn't there")
	}

	// A shared value without ${HL_APP} would put every app in one folder: refused.
	before := f.read(filepath.Join(lab, "hl.yml"))
	r = f.hl("set", "env.BACKUP_LOCATION="+drive)
	if r.code != 2 {
		t.Fatalf("want a usage error: %s", r)
	}
	contains(t, "no ${HL_APP}", r.errOut, "must contain ${HL_APP}", "hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}'")
	if f.read(filepath.Join(lab, "hl.yml")) != before {
		t.Errorf("hl.yml changed")
	}
	// An app's own value is only that app's.
	f.must("set", "notes", "env.BACKUP_LOCATION="+drive+"/mine")
}

// hl backup with no app passes over a stopped app (its data hasn't changed) and says how old its
// newest backup is; named, it is backed up as before.
func TestBackupSkipsStoppedApps(t *testing.T) {
	f, lab := backupLab(t, ctr("hl-notes", "web", "exited", "Exited (0) 1 hour ago", ""))
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: newest + "\n"})
	r := f.must("backup")
	contains(t, "stopped", r.out, "notes: not running, last backup none")
	if cs := f.find(runBackupArgs + " create"); len(cs) > 0 {
		t.Errorf("backed up a stopped app: %v", cs)
	}

	dir := filepath.Join(lab, "apps", "notes", "backups")
	touch(t, filepath.Join(dir, "notes-"+stamp(3*time.Hour)+".tar.gz"), time.Now())
	r = f.must("backup")
	contains(t, "stopped", r.out, "notes: not running, last backup 3h ago")

	f.must("backup", "notes")
	if cs := f.find(runBackupArgs + " create"); len(cs) != 1 {
		t.Errorf("a named app wasn't backed up: %v", cs)
	}
}

// With BACKUP_LOCATION pointing elsewhere, hl makes that folder and not data/<app>/backups.
func TestBackupLocationElsewhereMakesNoLocalFolder(t *testing.T) {
	f := newFake(t)
	notes := f.app("notes", notesModel)
	drive := filepath.Join(f.home, "drive")
	if err := os.Mkdir(drive, 0o755); err != nil {
		t.Fatal(err)
	}
	lab := f.lab("lab", "env: {BACKUP_LOCATION: '"+drive+"/${HL_APP}'}\napps:\n  notes: {path: '"+notes+"'}\n")
	f.must("up", "notes")
	if _, err := os.Stat(filepath.Join(drive, "notes")); err != nil {
		t.Errorf("the drive's folder wasn't made: %v", err)
	}
	if _, err := os.Stat(filepath.Join(lab, "apps", "notes", "backups")); err == nil {
		t.Errorf("made apps/notes/backups, though BACKUP_LOCATION points elsewhere")
	}
}

// A homelab-wide BACKUP_LOCATION is for the apps with the contract: an app without it gets no
// folder and no warning. An app's own value wins, and hl set and hl status name it.
func TestSharedBackupLocation(t *testing.T) {
	f, lab := backupLab(t,
		ctr("hl-notes", "web", "running", "Up 1 minute (healthy)", ""),
		ctr("hl-notes", "backup", "running", "Up 1 minute", ""))
	f.must("up")
	drive := filepath.Join(f.home, "drive")
	if err := os.Mkdir(drive, 0o755); err != nil {
		t.Fatal(err)
	}
	f.must("set", "notes", "env.BACKUP_LOCATION=${HL_BACKUPS}")
	r := f.must("set", "env.BACKUP_LOCATION="+drive+"/${HL_APP}")
	contains(t, "set", r.out, "note: these apps set their own BACKUP_LOCATION, which wins over this one", "  hl set notes env.BACKUP_LOCATION=\n")
	r = f.must("status")
	contains(t, "status", r.out, "backups are only on this disk; optional, to keep them on another disk or a synced folder: notes sets its own BACKUP_LOCATION, which wins over the homelab's: hl set notes env.BACKUP_LOCATION=")
	lacks(t, "status", r.out, "hl set 'env.BACKUP_LOCATION=<folder>/${HL_APP}'")
	contains(t, "doctor", f.must("doctor").out, "hl set notes env.BACKUP_LOCATION=")

	r = f.must("up")
	if _, err := os.Stat(filepath.Join(drive, "static")); err == nil {
		t.Errorf("made a backup folder for static, which has no backup contract")
	}
	if _, err := os.Stat(filepath.Join(lab, "apps", "notes", "backups")); err != nil {
		t.Errorf("notes' own folder wasn't made: %v", err)
	}
	r = f.must("set", "notes", "env.BACKUP_LOCATION=")
	lacks(t, "set", r.out, "note:")
	f.must("up")
	if _, err := os.Stat(filepath.Join(drive, "notes")); err != nil {
		t.Errorf("notes' folder on the drive wasn't made: %v", err)
	}

	// A drive that isn't there: a warning for notes only.
	f.must("set", "env.BACKUP_LOCATION="+filepath.Join(f.home, "unmounted")+"/${HL_APP}")
	r = f.must("up")
	contains(t, "up", r.errOut, "backup folder "+filepath.Join(f.home, "unmounted", "notes"))
	lacks(t, "up", r.errOut, filepath.Join(f.home, "unmounted", "static"))
}
