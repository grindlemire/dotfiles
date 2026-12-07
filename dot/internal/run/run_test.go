package run_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

func TestFormat(t *testing.T) {
	got := run.Format("git", "-c", "credential.helper=", "commit", "-m", "it's done")
	want := `git -c credential.helper= commit -m 'it'\''s done'`
	if got != want {
		t.Errorf("Format = %s, want %s", got, want)
	}
}

func TestRunnerDryRunAndEnv(t *testing.T) {
	var out strings.Builder
	r := run.Runner{DryRun: true, Out: &out}
	if err := r.Run("sh", "-c", "exit 1"); err != nil {
		t.Fatalf("dry run ran the command: %v", err)
	}
	if !strings.Contains(out.String(), "would run: sh -c 'exit 1'") {
		t.Errorf("dry run printed %q", out.String())
	}
	got, err := run.Runner{Env: []string{"DOT_TEST_X=42"}}.Output("sh", "-c", "echo $DOT_TEST_X")
	if err != nil || got != "42" {
		t.Errorf("Output = %q, %v", got, err)
	}
	_, err = run.Output("sh", "-c", "echo oops >&2; exit 3")
	if err == nil || !strings.Contains(err.Error(), "oops") || run.ExitCode(err) != 3 {
		t.Errorf("error = %v (code %d); want stderr and exit code 3", err, run.ExitCode(err))
	}
}

func TestLookLocalBin(t *testing.T) {
	home := runtest.FakeHome(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("DOT_CHEZMOI", "")
	if run.Has("chezmoi-dot-test") {
		t.Fatal("found a program that doesn't exist")
	}
	p := filepath.Join(home, ".local", "bin", "chezmoi")
	runtest.Write(t, p, "#!/bin/sh\n")
	runtest.Must(t, os.Chmod(p, 0o755))
	if got, ok := run.Look("chezmoi"); !ok || got != p {
		t.Errorf("Look = %q, %v; want ~/.local/bin/chezmoi", got, ok)
	}
	other := filepath.Join(home, "other-chezmoi")
	runtest.Write(t, other, "#!/bin/sh\n")
	t.Setenv("DOT_CHEZMOI", other)
	if got, _ := run.Look("chezmoi"); got != other {
		t.Errorf("Look with DOT_CHEZMOI = %q", got)
	}
}

func TestGitState(t *testing.T) {
	home := runtest.FakeHome(t)
	remote := runtest.NewRemote(t)
	clone := filepath.Join(home, "dotfiles")
	remote.Clone(t, clone)

	if b := run.CurrentBranch(clone); b != "main" {
		t.Errorf("CurrentBranch = %q", b)
	}
	if b := run.DefaultBranch(clone); b != "main" {
		t.Errorf("DefaultBranch = %q", b)
	}
	if same, known := run.UpToDateFast(clone); !known || !same {
		t.Errorf("UpToDateFast = %v, %v; want up to date", same, known)
	}
	if n, ok := run.Behind(clone); !ok || n != 0 {
		t.Errorf("Behind = %d, %v", n, ok)
	}

	remote.Commit(t, "a", "1")
	remote.Commit(t, "b", "2")
	runtest.Git(t, clone, "fetch", "--quiet")
	if same, _ := run.UpToDateFast(clone); same {
		t.Error("UpToDateFast after fetch says up to date; want behind (or unknown)")
	}
	if n, ok := run.Behind(clone); !ok || n != 2 {
		t.Errorf("Behind = %d, %v; want 2", n, ok)
	}

	// Packed refs are read too.
	runtest.Git(t, clone, "pack-refs", "--all")
	runtest.Git(t, clone, "merge", "--quiet", "--ff-only", "@{u}")
	runtest.Git(t, clone, "pack-refs", "--all")
	if same, known := run.UpToDateFast(clone); !known || !same {
		t.Errorf("UpToDateFast with packed refs = %v, %v", same, known)
	}

	if d, _ := run.Dirty(clone); d != "" {
		t.Errorf("Dirty = %q", d)
	}
	runtest.Write(t, filepath.Join(clone, "new"), "x")
	if d, _ := run.Dirty(clone); d != "?? new" {
		t.Errorf("Dirty = %q", d)
	}

	// Detached HEAD: the fast path defers to git.
	runtest.Git(t, clone, "checkout", "--quiet", "--detach")
	if _, known := run.UpToDateFast(clone); known {
		t.Error("UpToDateFast claimed to know on a detached HEAD")
	}
	if b := run.CurrentBranch(clone); b != "" {
		t.Errorf("CurrentBranch detached = %q", b)
	}
}

// TestIsTerminal: /dev/null is a character device but not a terminal, and
// neither is a pipe.
func TestIsTerminal(t *testing.T) {
	null, err := os.Open(os.DevNull)
	runtest.Must(t, err)
	defer null.Close()
	if run.IsTerminal(null) {
		t.Error("/dev/null counted as a terminal")
	}
	r, w, err := os.Pipe()
	runtest.Must(t, err)
	defer r.Close()
	defer w.Close()
	if run.IsTerminal(r) {
		t.Error("a pipe counted as a terminal")
	}
}
