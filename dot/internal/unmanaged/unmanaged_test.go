package unmanaged

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

func TestFind(t *testing.T) {
	home := runtest.FakeHome(t)
	h := func(p string) string { return filepath.Join(home, p) }
	for _, p := range []string{".zshrc", ".npmrc", ".zsh_history", ".DS_Store", ".zcompdump-box1", "notes.txt",
		".config/git/config", ".config/tool/a.toml", ".config/dots/config.toml", ".config/chezmoi/chezmoi.toml"} {
		runtest.Write(t, h(p), "x")
	}
	for _, d := range []string{".cache/x", ".local/share/x", ".ssh", ".claude/skills"} {
		runtest.Must(t, os.MkdirAll(h(d), 0o755))
	}
	managed := map[string]bool{
		h(".zshrc"): true, h(".config"): true, h(".config/git"): true, h(".config/git/config"): true,
		h(".claude/skills/x"): true, // something inside ~/.claude is managed
	}
	top, xdg := Find(managed)
	if want := []string{h(".npmrc"), h(".ssh")}; !reflect.DeepEqual(top, want) {
		t.Errorf("home: got %v, want %v", top, want)
	}
	if want := []string{h(".config/tool")}; !reflect.DeepEqual(xdg, want) {
		t.Errorf("~/.config: got %v, want %v", xdg, want)
	}
}

func TestManagedCorp(t *testing.T) {
	home := runtest.FakeHome(t)
	cfg := config.Defaults("acme")
	cfg.Profile = "corp"
	runtest.Write(t, filepath.Join(cfg.PublicDir, "home/dot_config/zsh/10-a.zsh"), "a")
	m, err := Managed(cfg, os.Stderr)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".zshrc", ".config/zsh/10-a.zsh", ".config/git/config"} {
		if !m[filepath.Join(home, p)] {
			t.Errorf("%s not counted as managed on corp", p)
		}
	}
}
