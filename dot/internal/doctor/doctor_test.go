package doctor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

func TestMiseProblems(t *testing.T) {
	out := `version: 2026.12.4

env_vars:
  (none)

2 problems found:

1. mise is not activated, run mise help activate or
   read documentation for activation instructions.

2. failed to load settings: No such file or directory (os error 2)

1 warning found:

1. something minor
`
	want := []string{
		"mise is not activated, run mise help activate or read documentation for activation instructions.",
		"failed to load settings: No such file or directory (os error 2)",
	}
	if got := miseProblems(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestCorpRepoChecks(t *testing.T) {
	runtest.FakeHome(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	cfg := config.Defaults("acme")
	cfg.Profile = "corp"
	var out strings.Builder
	r := &Report{out: &out}
	Run(cfg, r)
	if r.fails != 1 || !strings.Contains(out.String(), "fail  dotfiles: not cloned") {
		t.Errorf("want one fail for the missing public clone:\n%s", out.String())
	}
	if strings.Contains(out.String(), "chezmoi") || strings.Contains(out.String(), "ssh agent") {
		t.Errorf("corp doctor checked full-profile things:\n%s", out.String())
	}
}

// TestGhostscriptIsNotGitStack: a gs on PATH that is Ghostscript is reported
// as such, not as GitStack's gs.
func TestGhostscriptIsNotGitStack(t *testing.T) {
	home := runtest.FakeHome(t)
	gs := filepath.Join(home, "bin", "gs")
	runtest.Write(t, gs, "#!/bin/sh\necho 10.08.0\n")
	runtest.Must(t, os.Chmod(gs, 0o755))
	t.Setenv("PATH", filepath.Dir(gs)+":/usr/bin:/bin")
	var out strings.Builder
	checkTools(true, &Report{out: &out})
	if !strings.Contains(out.String(), "isn't GitStack's gs") {
		t.Errorf("Ghostscript not called out:\n%s", out.String())
	}
}

// TestSigningFollowsGit: the signing settings come from where git reads
// them, includes too. An empty ~/.gitconfig next to the XDG config made
// git config --global read only ~/.gitconfig, so doctor said no key was set.
func TestSigningFollowsGit(t *testing.T) {
	home := runtest.FakeHome(t)
	runtest.Write(t, filepath.Join(home, ".config/git/config"), "[include]\n\tpath = ~/.config/git/identity\n")
	runtest.Write(t, filepath.Join(home, ".config/git/identity"), "[user]\n\tsigningkey = ssh-ed25519 AAAA\n[commit]\n\tgpgsign = true\n[gpg]\n\tformat = ssh\n")
	runtest.Write(t, filepath.Join(home, ".gitconfig"), "")
	var out strings.Builder
	checkSigning(&Report{out: &out})
	if got := out.String(); got != "ok    git signing: ssh signing on\n" {
		t.Errorf("got %q", got)
	}
}

// TestGitconfigOverrides: keys in ~/.gitconfig that the managed config (with
// its includes) also sets, and includes there, are reported; a tool's own
// keys are not.
func TestGitconfigOverrides(t *testing.T) {
	home := runtest.FakeHome(t)
	runtest.Write(t, filepath.Join(home, ".config/git/config"), "[pull]\n\trebase = false\n[include]\n\tpath = ~/.config/git/identity\n")
	runtest.Write(t, filepath.Join(home, ".config/git/identity"), "[user]\n\temail = me@example.com\n")
	check := func(gitconfig string) string {
		t.Helper()
		runtest.Write(t, filepath.Join(home, ".gitconfig"), gitconfig)
		var out strings.Builder
		checkGitconfigOverrides(&Report{out: &out})
		return out.String()
	}
	if got := check(""); got != "ok    git: ~/.gitconfig overrides no managed setting\n" {
		t.Errorf("empty: %q", got)
	}
	if got := check("[credential \"https://github.com\"]\n\thelper = gh\n"); !strings.HasPrefix(got, "ok ") {
		t.Errorf("a tool's key: %q", got)
	}
	got := check("[user]\n\temail = old@example.com\n[pull]\n\trebase = true\n[include]\n\tpath = ~/old.gitconfig\n")
	if !strings.Contains(got, "sets user.email, pull.rebase, include.path, which win") {
		t.Errorf("overrides: %q", got)
	}
}

// TestLeftoverLinks: a link into a clone that no source manages is a
// leftover; managed links, links elsewhere, links deeper than the walk and
// anything inside a clone are not reported.
func TestLeftoverLinks(t *testing.T) {
	home := runtest.FakeHome(t)
	h := func(p string) string { return filepath.Join(home, p) }
	clone := h("dotfiles")
	runtest.Write(t, filepath.Join(clone, "mise/config.toml"), "[tools]\n")
	runtest.Write(t, filepath.Join(clone, "home/dot_zshrc"), "\n")
	link := func(target, dest string) {
		t.Helper()
		runtest.Must(t, os.MkdirAll(filepath.Dir(h(target)), 0o755))
		runtest.Must(t, os.Symlink(dest, h(target)))
	}
	link(".config/mise/config.toml", filepath.Join(clone, "mise/config.toml")) // leftover
	link(".zshrc", filepath.Join(clone, "home/dot_zshrc"))                     // managed
	link(".config/other", "/somewhere/else")                                   // not into a repo
	link(".config/a/b/deep", filepath.Join(clone, "mise/config.toml"))         // deeper than the walk
	link("dotfiles/inner", filepath.Join(clone, "mise"))                       // inside the clone
	link(".ssh/old", "../dotfiles/mise/config.toml")                           // relative, leftover

	repos := fsx.NewRepos(clone, h("dotfiles-private"))
	got := leftoverLinks(home, repos, map[string]bool{h(".zshrc"): true})
	want := [][2]string{
		{h(".config/mise/config.toml"), filepath.Join(clone, "mise/config.toml")},
		{h(".ssh/old"), filepath.Join(clone, "mise/config.toml")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestDotsCopies(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for _, d := range []string{a, b} {
		runtest.Write(t, filepath.Join(d, "dots"), "#!/bin/sh\n")
		runtest.Must(t, os.Chmod(filepath.Join(d, "dots"), 0o755))
	}
	// the same folder twice counts once
	got := dotsCopies(strings.Join([]string{a, b, a, filepath.Join(a, "missing")}, string(os.PathListSeparator)))
	want := []string{filepath.Join(a, "dots"), filepath.Join(b, "dots")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := dotsCopies(a); len(got) != 1 {
		t.Errorf("one copy: %q", got)
	}
}
