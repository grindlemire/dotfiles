package run

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

func fakeGS(t *testing.T, dir, script string) string {
	t.Helper()
	p := filepath.Join(dir, "gs")
	runtest.Write(t, p, "#!/bin/sh\n"+script+"\n")
	runtest.Must(t, os.Chmod(p, 0o755))
	return p
}

// TestGitStack: Ghostscript's gs comes first on PATH and reads stdin, as
// its interactive prompt does; GitStack's gs is found after it.
func TestGitStack(t *testing.T) {
	home := runtest.FakeHome(t)
	ghost := filepath.Join(home, "usr-bin")
	mise := filepath.Join(home, "shims")
	// cat waits for stdin to close: with the test's stdin it could hang.
	fakeGS(t, ghost, `cat >/dev/null; echo 10.08.0`)
	want := fakeGS(t, mise, `[ "$1" = --version ] && echo "gs version 0.22.0"`)
	t.Setenv("PATH", ghost+string(os.PathListSeparator)+mise+string(os.PathListSeparator)+"/usr/bin:/bin")

	if got, ok := GitStack(); !ok || got != want {
		t.Fatalf("GitStack = %q, %v; want %s", got, ok, want)
	}
	if got, ok := Look("gs"); !ok || got != want {
		t.Errorf(`Look("gs") = %q, %v; want GitStack's`, got, ok)
	}
	// Cached: the answer holds for the same PATH.
	runtest.Must(t, os.Remove(want))
	if got, ok := GitStack(); !ok || got != want {
		t.Errorf("not cached: %q, %v", got, ok)
	}

	// Only Ghostscript: no GitStack gs.
	t.Setenv("PATH", ghost+string(os.PathListSeparator)+"/usr/bin:/bin")
	if got, ok := GitStack(); ok {
		t.Errorf("Ghostscript taken for GitStack: %s", got)
	}
	if got, ok := Look("gs"); ok {
		t.Errorf(`Look("gs") found %s`, got)
	}

	// dots' own folder counts too.
	local := fakeGS(t, filepath.Join(home, ".local", "bin"), `echo "gs version 0.22.0"`)
	t.Setenv("PATH", "/usr/bin:/bin")
	if got, ok := GitStack(); !ok || got != local {
		t.Errorf("GitStack = %q, %v; want %s", got, ok, local)
	}
}

// TestGitStackTimeout: a gs that never answers is given up on.
func TestGitStackTimeout(t *testing.T) {
	home := runtest.FakeHome(t)
	fakeGS(t, home, `sleep 30`)
	t.Setenv("PATH", home+string(os.PathListSeparator)+"/usr/bin:/bin")
	defer func(d time.Duration) { gitStackTimeout = d }(gitStackTimeout)
	gitStackTimeout = 200 * time.Millisecond
	start := time.Now()
	if got, ok := GitStack(); ok {
		t.Errorf("GitStack = %s", got)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %s", d)
	}
}
