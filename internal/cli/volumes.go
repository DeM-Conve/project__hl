package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/gen"
)

// staleVolumes fixes the Docker volumes of an app whose homelab folder moved. hl turns named
// volumes into bind volumes on data/<app>/<volume>, and Docker keeps the folder a volume was
// created with, so after a move compose would mount the old path (or ask whether to recreate
// the volume). For each such volume that points elsewhere, the app's containers are removed
// (`compose down`, volumes kept) and the Docker volume deleted, so `up` creates it again on
// the folder hl wants now. Data folders are never touched: the volume is only a pointer.
func staleVolumes(ctx context.Context, cfg *config.Config, inv *inventory, name string, p *compose.Project, m *compose.Model) error {
	out, err := docker(ctx, "volume", "ls", "--filter", "label="+defaults.ComposeProjectLabel+"="+p.Name,
		"--format", `{{.Name}}`+"\t"+`{{.Label "`+defaults.ComposeVolumeLabel+`"}}`)
	if err != nil {
		return nil // a real Docker problem shows in `up`
	}
	keys := map[string]string{} // Docker volume name -> the app's volume key
	var names []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		n, key, _ := strings.Cut(l, "\t")
		// Only volumes hl manages: the ones the override binds to data/<app>/<key>.
		if v, ok := m.Volumes[key]; ok && n != "" && gen.Managed(v) {
			keys[n] = key
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	out, err = docker(ctx, append([]string{"volume", "inspect", "--format", `{{.Name}}` + "\t" + `{{index .Options "device"}}`}, names...)...)
	if err != nil {
		return nil
	}
	type move struct{ volume, from, to string }
	var stale []move
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		n, device, _ := strings.Cut(l, "\t")
		want := filepath.Join(cfg.DataDir(name), keys[n])
		if keys[n] != "" && device != "" && !sameFolder(device, want) {
			stale = append(stale, move{n, device, want})
		}
	}
	if len(stale) == 0 {
		return nil
	}
	if len(inv.of(p.Name)) > 0 {
		say("%s: the homelab folder moved - removing its containers to re-point its volumes (data stays)", name)
		if err := p.Run(ctx, "down"); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	for _, mv := range stale {
		if _, err := docker(ctx, "volume", "rm", mv.volume); err != nil {
			users, _ := docker(ctx, "ps", "--all", "--filter", "volume="+mv.volume, "--format", "{{.Names}}")
			return withHint(fmt.Errorf("%s: Docker volume %s still points to %s, and removing it failed: %w", name, mv.volume, mv.from, err),
				"containers using it: %s - remove them, then `hl up %s` again (the data in %s is not touched)",
				strings.Join(strings.Fields(users), ", "), name, mv.to)
		}
		say("%snote:%s %s: volume %s pointed to %s (the homelab moved?); it is re-created on %s", yellow, reset, name, mv.volume, mv.from, mv.to)
	}
	return nil
}

// sameFolder reports whether two paths lead to one folder, through any symlinks. The end of a
// path need not exist: what does exist above it is resolved.
func sameFolder(a, b string) bool { return resolved(a) == resolved(b) }

func resolved(path string) string {
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(resolved(parent), filepath.Base(path))
}
