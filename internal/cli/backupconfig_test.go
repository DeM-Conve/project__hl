package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// hl backup and restore refuse an app whose BACKUP_LOCATION is only hl's default, say the one
// command that configures it, and run once it is set in any of the three places.
func TestBackupNeedsConfiguration(t *testing.T) {
	const command = "hl set 'env.BACKUP_LOCATION=${HL_DATA}/backups'"
	for _, where := range []string{"homelab", "app", "dotenv"} {
		t.Run(where, func(t *testing.T) {
			f := newFake(t)
			notes := f.app("notes", notesModel)
			lab := f.lab("lab", "apps:\n  notes: {path: '"+notes+"'}\n")
			f.containers(ctr("hl-notes", "web", "running", "Up 1 minute (healthy)", ""),
				ctr("hl-notes", "backup", "running", "Up 1 minute", "")+"\t1")
			f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: newest + "\n"})

			for _, args := range [][]string{{"backup"}, {"backup", "notes"}, {"restore", "notes"}, {"restore", "notes", older, "--yes"}} {
				r := f.hl(args...)
				if r.code != 1 {
					t.Fatalf("hl %v: want a refusal: %s", args, r)
				}
				contains(t, "refusal", r.errOut, "notes: backups are not configured", command)
			}
			if runs := f.find("run --rm"); len(runs) > 0 {
				t.Errorf("ran the backup service: %v", runs)
			}
			contains(t, "status", f.must("status").out, "not configured", command)
			contains(t, "doctor", f.must("doctor").out, "app notes: backups not configured", command)

			switch where {
			case "homelab":
				f.must("set", "env.BACKUP_LOCATION=${HL_DATA}/backups")
			case "app":
				f.must("set", "notes", "env.BACKUP_LOCATION=${HL_DATA}/backups")
			case "dotenv":
				env := "BACKUP_LOCATION=" + filepath.Join(lab, "data", "notes", "backups") + "\n"
				if err := os.WriteFile(filepath.Join(notes, ".env"), []byte(env), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			f.must("backup", "notes")
			cs := f.find(runBackupArgs + " create")
			want := filepath.Join(lab, "data", "notes", "backups")
			// An app's .env is compose's to read, so hl passes no value of its own.
			if where == "dotenv" {
				want = ""
			}
			if len(cs) != 1 || cs[0].Env["BACKUP_LOCATION"] != want {
				t.Errorf("BACKUP_LOCATION: %v, want %q", cs, want)
			}
			lacks(t, "status", f.must("status").out, "not configured")
		})
	}
}

// hl init leaves the choice to the user: it writes no BACKUP_LOCATION and says how to.
func TestInitLeavesBackupsUnconfigured(t *testing.T) {
	f := newFake(t)
	lab := filepath.Join(f.home, "lab")
	r := f.must("init", lab, "--yes")
	contains(t, "plan", r.out, "backups", "not configured", configureBackups)
	lacks(t, "hl.yml", f.read(filepath.Join(lab, "hl.yml")), "BACKUP_LOCATION")
	contains(t, "gitignore", f.read(filepath.Join(lab, ".gitignore")), "data/*/*\n", "/generated/\n/.hl\n")
}

// With no app, the configured ones are still backed up and the others fail the command.
func TestBackupAllWithOneUnconfigured(t *testing.T) {
	f := newFake(t)
	lab := "apps:\n  notes: {path: '" + f.app("notes", notesModel) + "'}\n" +
		"  other: {path: '" + f.app("other", notesModel) + "', env: {BACKUP_LOCATION: '${HL_DATA}/backups'}}\n"
	f.lab("lab", lab)
	f.containers(ctr("hl-notes", "web", "running", "Up", ""), ctr("hl-other", "web", "running", "Up", ""))
	f.on(rule{Match: []string{runBackupArgs + " create"}, Stdout: "other-20261123-030000.tar.gz\n"})
	r := f.hl("backup")
	if r.code != 1 {
		t.Fatalf("want a failure: %s", r)
	}
	contains(t, "refused", r.errOut, "notes: backups are not configured", "1 of 2 apps failed: notes")
	contains(t, "made", r.out, "backed up: other")
}

// A homelab-wide BACKUP_LOCATION overrides an app's .env: hl says so, and hints per app.
func TestBackupDotEnvNotOverriddenSilently(t *testing.T) {
	f := newFake(t)
	own := f.app("own", notesModel)
	if err := os.WriteFile(filepath.Join(own, ".env"), []byte("BACKUP_LOCATION=/mnt/mine # drive\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.lab("lab", "apps:\n  notes: {path: '"+f.app("notes", notesModel)+"'}\n  own: {path: '"+own+"'}\n")
	r := f.hl("backup", "notes")
	contains(t, "hint", r.errOut, "hl set notes 'env.BACKUP_LOCATION=${HL_DATA}/backups'")
	lacks(t, "hint", r.errOut, "hl set 'env.BACKUP_LOCATION")
	r = f.must("set", "env.BACKUP_LOCATION=${HL_DATA}/backups")
	contains(t, "set", r.out, "overrides", "hl set own 'env.BACKUP_LOCATION=/mnt/mine'")
}
