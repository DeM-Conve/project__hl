package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/DeM-Conve/project__hl/internal/defaults"
)

// Tests that edit hl.yml take its lock, which is in the user's state folder.
func TestMain(m *testing.M) {
	state, err := os.MkdirTemp("", "hl state ")
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("XDG_STATE_HOME", state)
	code := m.Run()
	_ = os.RemoveAll(state)
	os.Exit(code)
}

func TestStateRoot(t *testing.T) {
	base := t.TempDir()
	a, b := filepath.Join(base, "a", "lab"), filepath.Join(base, "b", "lab")
	for _, d := range []string{a, b} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(a, link); err != nil {
		t.Skip("needs symlinks:", err)
	}
	if StateRoot(a) == StateRoot(b) {
		t.Error("two homelabs share a folder")
	}
	if StateRoot(a) != StateRoot(link) {
		t.Error("a symlink to the homelab gives another folder")
	}
	if err := EnsureState(link); err != nil {
		t.Fatal(err)
	}
	if got := StateOwner(StateRoot(a)); got != realDir(a) {
		t.Errorf("owner %q", got)
	}
	if got := StateOwner(StateRoot(b)); got != "" {
		t.Errorf("owner of one never made: %q", got)
	}

	home := filepath.Join(base, "user")
	t.Setenv("HOME", home)
	for _, xdg := range []string{"", "relative"} {
		t.Setenv("XDG_STATE_HOME", xdg)
		if got, want := filepath.Dir(StateRoot(a)), filepath.Join(home, ".local", "state", defaults.UserStateDir); got != want {
			t.Errorf("XDG_STATE_HOME=%q: %s, want it in %s", xdg, got, want)
		}
	}
}
