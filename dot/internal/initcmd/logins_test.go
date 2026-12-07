package initcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

// TestLoginsDontHang: a login check that never finishes (here gh, and a
// child it started) can't hold up the checklist: every line still comes
// out, in order, the hung one marked as unknown.
func TestLoginsDontHang(t *testing.T) {
	home := runtest.FakeHome(t)
	bin := filepath.Join(home, "bin")
	tool := func(name, script string) {
		runtest.Write(t, filepath.Join(bin, name), "#!/bin/sh\n"+script)
		runtest.Must(t, os.Chmod(filepath.Join(bin, name), 0o755))
	}
	tool("gh", "sleep 30 &\nsleep 30\n")
	tool("op", "exit 0\n")
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	old := loginTimeout
	t.Cleanup(func() { loginTimeout = old })
	loginTimeout = 300 * time.Millisecond

	start := time.Now()
	out := captureOutput(t, printLogins)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("printLogins took %s", d)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 4 ||
		!strings.HasPrefix(lines[0], "  [?] gh      couldn't tell") ||
		!strings.HasPrefix(lines[2], "  [x] op      logged in") ||
		!strings.HasPrefix(lines[3], "  [ ] claude  not installed") {
		t.Errorf("checklist:\n%s", out)
	}
}
