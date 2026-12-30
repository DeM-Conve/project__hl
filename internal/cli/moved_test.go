package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/config"
)

// Reached through a symlink, a healthy app keeps its containers and volumes.
func TestUpThroughSymlinkKeepsVolumes(t *testing.T) {
	f, lab := movedVolumes(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(lab, link); err != nil {
		t.Fatal(err)
	}
	f.containers(ctr("hl-blog", "web", "running", "Up", filepath.Join(config.StateRoot(lab), "apps", "blog", "override.yml")))
	f.on(rule{Match: []string{"volume ls"}, Stdout: "hl-blog_pgdata\tpgdata\n"})
	f.on(rule{Match: []string{"volume inspect"}, Stdout: "hl-blog_pgdata\t" + filepath.Join(lab, "apps", "blog", "data", "pgdata") + "\n"})
	f.must("--home", link, "up", "blog")
	if got := f.find("volume rm"); len(got) != 0 {
		t.Errorf("removed: %v", got)
	}
	if got := f.find("--project-name hl-blog", " down"); len(got) != 0 {
		t.Errorf("took down: %v", got)
	}
}

// A moved homelab whose old containers are still there, stopped, starts again.
func TestUpMovedHomelabWithOldContainers(t *testing.T) {
	f, _ := movedVolumes(t)
	f.containers(ctr("hl-blog", "web", "exited", "Exited (0)", "/old/lab/apps/blog/generated/override.yml"))
	f.on(rule{Match: []string{"volume ls"}, Stdout: "hl-blog_pgdata\tpgdata\n"})
	f.on(rule{Match: []string{"volume inspect"}, Stdout: "hl-blog_pgdata\t/old/lab/apps/blog/data/pgdata\n"})
	f.must("up", "blog")
	if got := f.find("volume rm"); len(got) != 1 {
		t.Errorf("want the volume re-created: %v", got)
	}
}

func TestOwnerWithCommaInPath(t *testing.T) {
	sep := "/srv/a,b/lab"
	inv := &inventory{byProject: map[string][]container{
		"p": {{configFiles: "/apps/x/compose.yml," + sep + "/apps/x/generated/override.yml", state: "running"}},
	}}
	if got := inv.owner(&config.Config{Dir: sep}, "p"); got != "" {
		t.Errorf("own project reported as %q", got)
	}
	if got := inv.owner(&config.Config{Dir: "/srv/other"}, "p"); got != sep {
		t.Errorf("owner = %q, want %q", got, sep)
	}
}
