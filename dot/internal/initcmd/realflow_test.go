package initcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/adopt"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// TestInitRealSourcesKeepGitconfigAway runs the whole dots init, Main, with
// this repo's own home/ as the public source and test/fixtures/private as
// the private one, on a machine whose ~/.config/git/config and ~/.ssh/config
// are the user's own. ~/.gitconfig must not appear while the git config is
// skipped (git would then send git config --global writes to it), whether
// init runs with --yes or asks. A ~/.gitconfig left empty by an earlier
// version must not upset a later init or dots adopt.
func TestInitRealSourcesKeepGitconfigAway(t *testing.T) {
	home := runtest.FakeHome(t)
	toolsPath(t)
	t.Setenv("DOTS_SKIP_TOOLS", "1")
	t.Setenv("TMPDIR", t.TempDir()) // chezmoi writes its scripts there
	h := func(p string) string { return filepath.Join(home, p) }
	root, err := filepath.Abs("../../..")
	runtest.Must(t, err)
	pub := runtest.NewRemote(t)
	pub.Commit(t, ".chezmoiroot", "home\n")
	pub.CommitTree(t, filepath.Join(root, "home"), "home")
	priv := runtest.NewRemote(t)
	priv.CommitTree(t, filepath.Join(root, "test", "fixtures", "private"), "")

	const gitBefore, sshBefore = "[user]\n\tname = Me\n", "Host box1\n  User me\n"
	runtest.Write(t, h(".config/git/config"), gitBefore)
	runtest.Must(t, os.MkdirAll(h(".ssh"), 0o700))
	runtest.Must(t, os.WriteFile(h(".ssh/config"), []byte(sshBefore), 0o600))

	args := []string{"acme", "--gui=false", "--public-remote", pub.Bare, "--private-remote", priv.Bare}
	initRun := func(extra ...string) string {
		t.Helper()
		code := 0
		out, _ := captureStdout(t, func() error {
			code = Main(append(append([]string{}, args...), extra...))
			return nil
		})
		if code != 0 {
			t.Fatalf("dots init %v exited %d\n%s", extra, code, out)
		}
		return out
	}
	noGitconfig := func(when, out string) {
		t.Helper()
		if _, err := os.Lstat(h(".gitconfig")); !os.IsNotExist(err) {
			t.Errorf("%s: ~/.gitconfig exists (%v)\n%s", when, err, out)
		}
		if b, _ := os.ReadFile(h(".config/git/config")); string(b) != gitBefore {
			t.Errorf("%s: git config = %q", when, b)
		}
		if b, _ := os.ReadFile(h(".ssh/config")); string(b) != sshBefore {
			t.Errorf("%s: ssh config = %q", when, b)
		}
	}

	out := initRun("--yes")
	noGitconfig("--yes", out)
	if !strings.Contains(out, "· ~/.gitconfig waits for ~/.config/git/config: ") {
		t.Errorf("--yes: no skip line for ~/.gitconfig:\n%s", out)
	}
	if _, err := os.Lstat(h(".config/git/private.gitconfig")); err != nil {
		t.Errorf("--yes: the private source wasn't applied: %v\n%s", err, out)
	}

	asked := fakeTerminal(t, false)
	out = initRun()
	noGitconfig("asked, answered no", out)
	if len(*asked) != 2 {
		t.Errorf("questions: %q\n%s", *asked, out)
	}

	// An empty ~/.gitconfig from an earlier version: init leaves it alone
	// and says nothing about it, and adopting still works.
	runtest.Must(t, os.WriteFile(h(".gitconfig"), nil, 0o644))
	out = initRun()
	if strings.Contains(out, "~/.gitconfig") {
		t.Errorf("init complained about the empty ~/.gitconfig:\n%s", out)
	}
	cfg, _, err := config.Load()
	runtest.Must(t, err)
	var aout strings.Builder
	if err := adopt.Run(cfg, []string{"~/.config/git/config"}, false, ui.New(&aout)); err != nil {
		t.Fatalf("dots adopt with an empty ~/.gitconfig: %v\n%s", err, aout.String())
	}
	if b, err := os.ReadFile(h(".config/git/local.gitconfig")); err != nil || string(b) != gitBefore {
		t.Errorf("local.gitconfig = %q, %v", b, err)
	}
	if fi, err := os.Lstat(h(".gitconfig")); err != nil || !fi.Mode().IsRegular() || fi.Size() != 0 {
		t.Errorf("~/.gitconfig after adopt: %v %v", fi, err)
	}
}
