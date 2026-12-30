package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/DeM-Conve/project__hl/internal/compose"
	"github.com/DeM-Conve/project__hl/internal/config"
	"github.com/DeM-Conve/project__hl/internal/defaults"
	"github.com/DeM-Conve/project__hl/internal/gen"
)

// dockerVolume is a Docker volume of an app: the app's own name for it (key) and the folder it is
// bound to, "" for an ordinary volume.
type dockerVolume struct {
	name, key, device string
	bind              bool // only a pointer to device, the way hl makes them (gen.Override)
}

// appVolumes lists the project's Docker volumes whose key passes keep. When Docker doesn't answer
// there are none: a real problem shows in `up`.
func appVolumes(ctx context.Context, project string, keep func(key string) bool) []dockerVolume {
	out, err := docker(ctx, "volume", "ls", "--filter", "label="+defaults.ComposeProjectLabel+"="+project,
		"--format", `{{.Name}}`+"\t"+`{{.Label "`+defaults.ComposeVolumeLabel+`"}}`)
	if err != nil {
		return nil
	}
	keys := map[string]string{} // Docker volume name -> the app's volume key
	var names []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if n, key, _ := strings.Cut(l, "\t"); n != "" && key != "" && keep(key) {
			keys[n] = key
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return nil
	}
	out, err = docker(ctx, append([]string{"volume", "inspect", "--format",
		`{{.Name}}` + "\t" + `{{index .Options "device"}}` + "\t" + `{{.Driver}} {{index .Options "type"}} {{index .Options "o"}}`}, names...)...)
	if err != nil {
		return nil
	}
	var vols []dockerVolume
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		n, rest, _ := strings.Cut(l, "\t")
		device, kind, _ := strings.Cut(rest, "\t")
		if keys[n] != "" {
			vols = append(vols, dockerVolume{name: n, key: keys[n], device: device, bind: kind == "local none bind"})
		}
	}
	return vols
}

// leftover reports whether v is a pointer hl made to the app's folder in the old layout
// (data/<app>/<volume>), which has moved to apps/<app>/data: nothing is there any more.
func leftover(cfg *config.Config, name string, v dockerVolume) bool {
	if !v.bind || cfg.OldLayout(name) || !sameFolder(v.device, filepath.Join(cfg.OldDataDir(name), v.key)) {
		return false
	}
	_, err := os.Lstat(v.device)
	return errors.Is(err, fs.ErrNotExist)
}

// dropLeftover removes a leftover volume. Docker refuses while any container uses it: then it
// stays, with a warning.
func dropLeftover(ctx context.Context, name string, v dockerVolume) {
	if _, err := docker(ctx, "volume", "rm", v.name); err != nil {
		warn("%s: Docker volume %s still points to %s, which has moved, and removing it failed: %v", name, v.name, v.device, err)
		return
	}
	say("%snote:%s %s: removed Docker volume %s, which only pointed to the old %s (data stays)", yellow, reset, name, v.name, v.device)
}

// staleVolumes fixes the Docker volumes of an app whose homelab folder moved. hl turns named
// volumes into bind volumes on apps/<app>/data/<volume>, and Docker keeps the folder a volume was
// created with, so after a move compose would mount the old path (or ask whether to recreate
// the volume). For each such volume that points elsewhere, the app's containers are removed
// (`compose down`, volumes kept) and the Docker volume deleted, so `up` creates it again on
// the folder hl wants now. Data folders are never touched: the volume is only a pointer.
//
// Compose's model has only the volumes a service uses. One the app no longer uses (its data
// location is a folder now) is removed when it is a leftover, and otherwise left alone.
func staleVolumes(ctx context.Context, cfg *config.Config, inv *inventory, name string, p *compose.Project, m *compose.Model) error {
	vols := appVolumes(ctx, p.Name, func(key string) bool {
		v, used := m.Volumes[key]
		return !used || gen.Managed(v)
	})
	type move struct{ volume, from, to string }
	var stale []move
	for _, v := range vols {
		if _, used := m.Volumes[v.key]; !used {
			if leftover(cfg, name, v) {
				dropLeftover(ctx, name, v)
			}
			continue
		}
		want := filepath.Join(cfg.DataDir(name), v.key)
		if v.device != "" && !sameFolder(v.device, want) {
			stale = append(stale, move{v.name, v.device, want})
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
