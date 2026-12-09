package update

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

func TestPull(t *testing.T) {
	home := runtest.FakeHome(t)
	remote := runtest.NewRemote(t)
	dir := filepath.Join(home, "dotfiles")
	remote.Clone(t, dir)
	repo := config.Repo{Name: "dotfiles", Dir: dir}
	pull := func(dryRun bool) string {
		t.Helper()
		var out strings.Builder
		p := ui.New(&out)
		p.Group("Repos")
		PrintRepos(p, []Pulled{Pull(repo, dryRun)}, dryRun)
		return out.String()
	}

	if out := pull(false); out != "  Repos     ✓ dotfiles up to date\n" {
		t.Errorf("got %q", out)
	}

	remote.Commit(t, "a", "1")
	want := "  Repos     · dotfiles would get 1 new commit\n" +
		"              what follows is for what is checked out now, before those commits\n"
	if out := pull(true); out != want {
		t.Errorf("dry run: %q", out)
	}
	if n, _ := run.Behind(dir); n != 1 {
		t.Fatalf("dry run moved the branch (behind %d)", n)
	}
	if out := pull(false); out != "  Repos     ✓ dotfiles 1 new commit\n" {
		t.Errorf("got %q", out)
	}
	remote.Commit(t, "home/dot_config/zsh/10-x.zsh", "x")
	if r := Pull(repo, false); r.New != 1 || !r.ShellChanged {
		t.Errorf("shell change not seen: %+v", r)
	}

	// A dirty tree is left alone.
	remote.Commit(t, "b", "2")
	runtest.Write(t, filepath.Join(dir, "README"), "local edit\n")
	if out := pull(false); !strings.Contains(out, "! dotfiles has uncommitted changes, so dots leaves it as it is\n") ||
		!strings.Contains(out, "fix: commit or stash them") {
		t.Errorf("dirty: %q", out)
	}
	if n, _ := run.Behind(dir); n != 1 {
		t.Errorf("dirty tree was updated (behind %d)", n)
	}
	runtest.Git(t, dir, "checkout", "--quiet", "--", "README")

	// Another branch is left alone.
	runtest.Git(t, dir, "checkout", "--quiet", "-b", "topic")
	if out := pull(false); !strings.Contains(out, "dotfiles is on branch topic, not main") || !strings.Contains(out, "fix: git -C ~/dotfiles switch main") {
		t.Errorf("other branch: %q", out)
	}
	runtest.Git(t, dir, "checkout", "--quiet", "main")

	// Local commits that diverge: reported, not merged.
	runtest.Write(t, filepath.Join(dir, "local"), "x")
	runtest.Git(t, dir, "add", "-A")
	runtest.Git(t, dir, "commit", "--quiet", "-m", "local")
	if out := pull(false); !strings.Contains(out, "dotfiles has commits of its own") {
		t.Errorf("diverged: %q", out)
	}
}

func TestRunCorpRelinks(t *testing.T) {
	home := runtest.FakeHome(t)
	remote := runtest.NewRemote(t)
	remote.Commit(t, "home/dot_zshrc", "z\n")
	cfg := config.Defaults("acme")
	cfg.Profile = "corp"
	remote.Clone(t, cfg.PublicDir)
	remote.Commit(t, "home/dot_config/zsh/10-new.zsh", "n\n")

	var out strings.Builder
	res, err := Run(cfg, false, ui.New(&out))
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, out.String())
	}
	want := "  Repos     ✓ dotfiles 1 new commit\n" +
		"  Files     ✓ linked 2: ~/.zshrc, ~/.config/zsh/10-new.zsh\n" // the fixture has no git config
	if !strings.HasPrefix(out.String(), want) || !res.ShellChanged {
		t.Errorf("got (shell changed %v):\n%s\nwant:\n%s", res.ShellChanged, out.String(), want)
	}
	if strings.Contains(out.String(), "mise") {
		t.Errorf("corp ran mise:\n%s", out.String())
	}
	if _, err := filepath.EvalSymlinks(filepath.Join(home, ".config/zsh/10-new.zsh")); err != nil {
		t.Error(err)
	}
}
