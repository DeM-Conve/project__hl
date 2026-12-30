package cli

// How old an app's newest backup is, read from the host folder its BACKUP_LOCATION points at:
// no container is started, so hl status stays fast.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// archiveName matches a contract archive, <app>-[<tag>-]YYYYmmdd-HHMMSS.tar.gz (contract §3).
var archiveName = regexp.MustCompile(`^.+-\d{8}-\d{6}\.tar\.gz$`)

// backupDir is the host folder the app's archives go to: its BACKUP_LOCATION (hl.yml, hl's
// default, or the app's own .env), a relative one resolved against the app's folder as compose
// does; "" when nothing sets it.
func backupDir(cfg *config.Config, name string, a *config.App) string {
	dir := envValue(cfg.AppEnv(name, a), defaults.BackupLocationVar)
	if dir == "" {
		dir, _ = config.EnvFileValue(filepath.Join(cfg.AppDir(a), defaults.AppEnvFile), defaults.BackupLocationVar)
	}
	if dir == "" {
		return ""
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(cfg.AppDir(a), dir)
	}
	return filepath.Clean(dir)
}

// isArchive reports whether name is one of app's contract archives (not a folder, not another
// app's archive in a shared folder, not a .partial one being written).
func isArchive(name, app string) bool {
	return strings.HasPrefix(name, app+"-") && archiveName.MatchString(name)
}

// isSafetyBackup reports whether app's archive name is a pre-restore safety backup.
func isSafetyBackup(name, app string) bool {
	return strings.HasPrefix(name, app+"-"+defaults.BackupReservedTag+"-")
}

// newestBackup is the modification time of app's newest archive in dir that isn't a pre-restore
// safety backup, and whether there is one. The file's time, not the one in its name: that is the
// app's TZ, which needn't be this machine's. Other files are ignored.
func newestBackup(dir, app string) (time.Time, bool) {
	_, t, ok := newestArchive(dir, app)
	return t, ok
}

// newestArchive is newestBackup with the archive's file name too.
func newestArchive(dir, app string) (string, time.Time, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", time.Time{}, false
	}
	name := ""
	var newest time.Time
	found := false
	for _, e := range entries {
		if e.IsDir() || !isArchive(e.Name(), app) || isSafetyBackup(e.Name(), app) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if t := info.ModTime(); !found || t.After(newest) {
			name, newest, found = e.Name(), t, true
		}
	}
	return name, newest, found
}

// backupAge says how old app's newest backup in dir is: "just now", "3h ago", "2d ago !" past
// defaults.BackupStaleAfter, "none" without one. stale is true for both of the last two.
func backupAge(dir, app string, now time.Time) (text string, stale bool) {
	t, ok := newestBackup(dir, app)
	if !ok {
		return "none", true
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		text = "just now"
	case d < time.Hour:
		text = fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		text = fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		text = fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	if d > defaults.BackupStaleAfter {
		return text + " !", true
	}
	return text, false
}

// appBackup is what hl status and hl doctor say about one app's backups.
type appBackup struct {
	// known: the app has the backup contract (a container of it has the label) or archives
	// in its folder; the others show "-".
	known bool
	age   string // "3h ago", "2d ago !", "none"
	stale bool
	// local: its BACKUP_LOCATION is inside the homelab's data folder, on this machine's disk.
	local bool
	dir   string
	// file is the newest archive's name in dir, "" without one.
	file string
	// problem is what is wrong with the folder (backupFolderProblem): backups fail.
	problem string
}

// backupOf reads an app's backup folder; inv may be nil (Docker unreachable). No container is
// started and no compose file is read.
func backupOf(cfg *config.Config, inv *inventory, name string, a *config.App, now time.Time) appBackup {
	dir := backupDir(cfg, name, a)
	b := appBackup{dir: dir, age: "-"}
	file, _, has := newestArchive(dir, name)
	if dir == "" || (!has && !inv.hasContract(cfg.ProjectName(name))) {
		return b
	}
	b.known, b.file = true, file
	b.age, b.stale = backupAge(dir, name, now)
	if b.problem = backupFolderProblem(dir); b.problem != "" {
		b.age, b.stale = "failing !", true
	}
	root := cfg.DataRoot()
	b.local = dir == root || strings.HasPrefix(dir, root+string(filepath.Separator))
	return b
}

// onlyLocal reports whether there are apps with backups and every one keeps them in the
// homelab's data folder. A path check, not a disk check: a synced folder on this disk is fine.
func onlyLocal(bs []appBackup) bool {
	n := 0
	for _, b := range bs {
		if !b.known {
			continue
		}
		if !b.local {
			return false
		}
		n++
	}
	return n > 0
}

// offMachineHint is how to move every app's backups off this machine.
const offMachineHint = "hl set 'env." + defaults.BackupLocationVar + "=<folder>/${" + defaults.AppVar + "}'"

// ownBackupLocation are the apps whose own env sets BACKUP_LOCATION: it wins over the homelab's.
func ownBackupLocation(cfg *config.Config) []string {
	var out []string
	for _, n := range cfg.Names() {
		if ownsEnv(cfg.Apps[n], defaults.BackupLocationVar) {
			out = append(out, n)
		}
	}
	return out
}

// unsetOwnBackupLocation is the command that makes an app use the homelab's BACKUP_LOCATION.
func unsetOwnBackupLocation(app string) string {
	return "hl set " + app + " env." + defaults.BackupLocationVar + "="
}

// localHint is how to get the backups off this disk: the homelab-wide setting, or, when that
// is set already, dropping the apps' own values that win over it.
func localHint(cfg *config.Config) string {
	if _, shared := cfg.Env[defaults.BackupLocationVar]; shared {
		if apps := ownBackupLocation(cfg); len(apps) > 0 {
			cmds := make([]string, len(apps))
			for i, a := range apps {
				cmds[i] = unsetOwnBackupLocation(a)
			}
			return fmt.Sprintf("%s %s its own %s, which wins over the homelab's: %s", strings.Join(apps, ", "),
				map[bool]string{true: "sets", false: "set"}[len(apps) == 1], defaults.BackupLocationVar, strings.Join(cmds, "; "))
		}
	}
	return offMachineHint
}
