package apply

import (
	"path/filepath"
	"testing"
)

func TestStepName(t *testing.T) {
	for target, want := range map[string]string{
		"/h/10-packages.sh":        "packages",
		"/h/20-mise.sh":            "tools",
		"/h/40-claude.sh":          "Claude",
		"/h/45-skills-disabled.sh": "skills",
		"/h/setup.sh":              "setup",
		"/h/x-y.sh":                "x y",
		"/h/30-macos.sh":           "macOS settings",
		"/h/70-identities.sh":      "git keys",
	} {
		if got := StepName(target); got != want {
			t.Errorf("StepName(%s) = %q, want %q", target, got, want)
		}
	}
}

func TestIsShellFile(t *testing.T) {
	home := fakeHome(t)
	for rel, want := range map[string]bool{
		".zshrc":                      true,
		".config/zsh/10-path.zsh":     true,
		".config/zshrc":               false,
		".config/git/config":          false,
		".config/mise/conf.d/10.toml": false,
	} {
		if got := IsShellFile(filepath.Join(home, rel)); got != want {
			t.Errorf("IsShellFile(~/%s) = %v", rel, got)
		}
	}
}

func TestFilesUpdatedHidesFolders(t *testing.T) {
	home := fakeHome(t)
	h := func(p string) string { return filepath.Join(home, p) }
	f := Files{Applied: []Applied{{Plan: &Plan{}, Updated: []string{h(".config/zsh"), h(".config/zsh/10-a.zsh"), h(".tool")}}}}
	got := f.Updated()
	if len(got) != 2 || got[0] != "~/.config/zsh/10-a.zsh" || got[1] != "~/.tool" {
		t.Errorf("Updated = %q", got)
	}
}
