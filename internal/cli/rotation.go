package cli

// Backup rotation: hl alone deletes the archives beyond keep_backups, right after hl backup and
// hl restore. Nothing else makes archives: hl's override keeps the apps' schedulers from running.

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/gen"
	"github.com/DeM-Conve/project__hl/internal/rotation"
)

// rotateBackups deletes an app's old archives after hl made or restored one, never the ones in
// protect. A problem is a warning: the backup or restore itself is done.
func rotateBackups(ctx context.Context, cfg *config.Config, name string, protect ...string) {
	a := cfg.Apps[name]
	dir := backupDir(cfg, name, a)
	if dir == "" || !exists(dir) {
		return
	}
	f := rotation.Folder{Dir: dir, Slug: archiveSlug(cfg, name, a, dir), Keep: cfg.Keep(a)}
	res, err := f.Rotate(ctx, protect...)
	if len(res.Deleted) > 0 {
		say("%sdeleted older backups (keeping %d): %s%s", dim, f.Keep, strings.Join(res.Deleted, ", "), reset)
	}
	if len(res.Unusable) > 0 {
		warn("%s: %s%s", name, rotation.UnusableNote, strings.Join(res.Unusable, ", "))
	}
	if err != nil && ctx.Err() == nil {
		warn("%s: old backups not deleted: %v", name, err)
	}
}

// dropRotationContainer removes what an earlier hl ran to delete scheduled backups: the
// container, its image and its generated folder. Without them it does nothing; a problem is a
// warning, and the next hl up tries again. While an app's scheduler still runs (hl up of another
// app, or one that failed) it stays: nothing else would delete that app's old backups.
func dropRotationContainer(ctx context.Context, cfg *config.Config) {
	inv, err := containers(ctx)
	if err != nil {
		return // Docker's trouble has been reported by the command itself
	}
	pn, dir := cfg.OldRotationProject(), filepath.Join(cfg.Dir, defaults.StateDir, defaults.OldRotationStateDir)
	runs := len(inv.of(pn)) > 0 && inv.owner(cfg, pn) == ""
	if !runs && !exists(dir) {
		return
	}
	if left := schedulers(cfg, inv); len(left) > 0 {
		say("%snote:%s the backup schedule of %s still runs, from before this hl - stop it with: hl up", yellow, reset, strings.Join(left, ", "))
		return
	}
	if runs {
		step("removing the backup rotation container (hl backup deletes old backups itself now)")
		if err := downByName(ctx, pn); err != nil {
			warn("backup rotation container not removed: %v", err)
			return
		}
	}
	// Another homelab's container may still use an image: Docker refuses to remove that one.
	out, _ := docker(ctx, "image", "ls", "--filter", "reference="+defaults.OldRotationImage, "--format", "{{.Repository}}:{{.Tag}}")
	for _, image := range strings.Fields(out) {
		_, _ = docker(ctx, "image", "rm", image)
	}
	removeOldRotation(dir)
}

// schedulers are this homelab's apps whose own backup scheduler runs: an earlier hl started it.
func schedulers(cfg *config.Config, inv *inventory) []string {
	var out []string
	for _, n := range cfg.Names() {
		pn := cfg.ProjectName(n)
		if !slices.ContainsFunc(inv.of(pn), func(c container) bool {
			return c.service == defaults.BackupService && (c.state == "running" || c.state == "restarting")
		}) || inv.owner(cfg, pn) != "" {
			continue
		}
		// Its override is where the hl that started it put it; gone, take it for a scheduler.
		override := ""
		for _, dir := range append([]string{cfg.StateDir(n)}, oldAppStates(cfg, n)...) {
			if b, err := os.ReadFile(filepath.Join(dir, defaults.OverrideFile)); err == nil {
				override = string(b)
				break
			}
		}
		if override == "" || gen.OffSchedule(override) {
			out = append(out, n)
		}
	}
	return out
}
