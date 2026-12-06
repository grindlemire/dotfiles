package update

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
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
		if err := Pull(repo, dryRun, &out); err != nil {
			t.Fatalf("Pull: %v", err)
		}
		return out.String()
	}

	if out := pull(false); !strings.Contains(out, "up to date") {
		t.Errorf("got %q", out)
	}

	remote.Commit(t, "a", "1")
	if out := pull(true); !strings.Contains(out, "would fast-forward 1 commit") {
		t.Errorf("dry run: %q", out)
	}
	if n, _ := run.Behind(dir); n != 1 {
		t.Fatalf("dry run moved the branch (behind %d)", n)
	}
	if out := pull(false); !strings.Contains(out, "fast-forwarded 1 commit") {
		t.Errorf("got %q", out)
	}

	// A dirty tree is left alone.
	remote.Commit(t, "b", "2")
	runtest.Write(t, filepath.Join(dir, "README"), "local edit\n")
	if out := pull(false); !strings.Contains(out, "uncommitted changes") {
		t.Errorf("dirty: %q", out)
	}
	if n, _ := run.Behind(dir); n != 1 {
		t.Errorf("dirty tree was updated (behind %d)", n)
	}
	runtest.Git(t, dir, "checkout", "--quiet", "--", "README")

	// Another branch is left alone.
	runtest.Git(t, dir, "checkout", "--quiet", "-b", "topic")
	if out := pull(false); !strings.Contains(out, "on branch topic, not main") {
		t.Errorf("other branch: %q", out)
	}
	runtest.Git(t, dir, "checkout", "--quiet", "main")

	// Local commits that diverge: reported, not merged.
	runtest.Write(t, filepath.Join(dir, "local"), "x")
	runtest.Git(t, dir, "add", "-A")
	runtest.Git(t, dir, "commit", "--quiet", "-m", "local")
	if out := pull(false); !strings.Contains(out, "can't fast-forward") {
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
	if err := Run(cfg, false, &out); err != nil {
		t.Fatalf("Run: %v\n%s", err, out.String())
	}
	for _, want := range []string{"fast-forwarded 1 commit", "linked ~/.zshrc", "linked ~/.config/zsh/10-new.zsh"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "mise") {
		t.Errorf("corp ran mise:\n%s", out.String())
	}
	if _, err := filepath.EvalSymlinks(filepath.Join(home, ".config/zsh/10-new.zsh")); err != nil {
		t.Error(err)
	}
}
