package initcmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

// captureStdout runs f with os.Stdout (which chezmoi inherits too) going to
// a pipe and returns what was written.
func captureStdout(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	runtest.Must(t, err)
	old := os.Stdout
	os.Stdout = w
	done := make(chan string)
	go func() {
		b, _ := io.ReadAll(r)
		done <- string(b)
	}()
	ferr := f()
	os.Stdout = old
	w.Close()
	return <-done, ferr
}

// TestInitOffersAdopt: after the safe apply, dots init offers to adopt the
// user's own git and ssh configs, but never under --yes or without a
// terminal, and only describes it under --dry-run.
func TestInitOffersAdopt(t *testing.T) {
	if _, ok := run.Look("chezmoi"); !ok {
		t.Skip("chezmoi not found on PATH or in $DOT_CHEZMOI")
	}
	home := runtest.FakeHome(t)
	h := func(p string) string { return filepath.Join(home, p) }
	remote := runtest.NewRemote(t)
	remote.Commit(t, ".chezmoiroot", "home\n")
	remote.Commit(t, "home/.chezmoi.toml.tmpl", "mode = \"symlink\"\n")
	remote.Commit(t, "home/dot_config/git/config", "[include]\n\tpath = ~/.config/git/local.gitconfig\n")
	remote.Commit(t, "home/create_empty_dot_gitconfig", "")
	remote.Commit(t, "home/private_dot_ssh/config.tmpl", "Include ~/.ssh/config.d/*.conf\n")
	remote.Commit(t, "home/private_dot_ssh/private_config.d/dot_keep", "")
	cfg := config.Defaults("acme")
	cfg.PrivateDir = h("dotfiles-private")
	remote.Clone(t, cfg.PublicDir)

	const gitBefore, sshBefore = "[user]\n\tname = Me\n", "Host box1\n  User me\n"
	runtest.Write(t, h(".config/git/config"), gitBefore)
	runtest.Must(t, os.MkdirAll(h(".ssh"), 0o700))
	runtest.Must(t, os.WriteFile(h(".ssh/config"), []byte(sshBefore), 0o600))

	oldTerm, oldConfirm := stdinIsTerminal, confirm
	t.Cleanup(func() { stdinIsTerminal, confirm = oldTerm, oldConfirm })
	var asked []string
	answer := false
	confirm = func(q string, def bool) bool {
		if def {
			t.Errorf("question defaults to yes: %s", q)
		}
		asked = append(asked, q)
		return answer
	}
	initRun := func(o *options, tty bool) string {
		t.Helper()
		stdinIsTerminal = func() bool { return tty }
		asked = nil
		out, err := captureStdout(t, func() error { return chezmoiInitApply(o, cfg, cfg.PublicRepo(), false) })
		if err != nil {
			t.Fatalf("chezmoiInitApply: %v\n%s", err, out)
		}
		return out
	}
	untouched := func(when string) {
		t.Helper()
		if b, _ := os.ReadFile(h(".config/git/config")); string(b) != gitBefore {
			t.Errorf("%s: git config = %q", when, b)
		}
		if b, _ := os.ReadFile(h(".ssh/config")); string(b) != sshBefore {
			t.Errorf("%s: ssh config = %q", when, b)
		}
		for _, p := range []string{".config/git/local.gitconfig", ".config/git/config.before-dots", ".ssh/config.d/00-local.conf", ".ssh/config.before-dots", ".gitconfig"} {
			if _, err := os.Lstat(h(p)); !os.IsNotExist(err) {
				t.Errorf("%s: ~/%s exists", when, p)
			}
		}
	}

	out := initRun(&options{yes: true}, true)
	untouched("--yes")
	if len(asked) > 0 || !strings.Contains(out, "~/.ssh/config: not adopted (--yes never adopts); dots adopt ~/.ssh/config keeps its settings") {
		t.Errorf("--yes: asked %q\n%s", asked, out)
	}
	if !strings.Contains(out, "; to keep its settings: dots adopt ~/.config/git/config") {
		t.Errorf("--yes: no adopt hint on the skip line:\n%s", out)
	}

	out = initRun(&options{}, false)
	untouched("no terminal")
	if len(asked) > 0 || !strings.Contains(out, "~/.config/git/config: not adopted (no terminal to ask)") {
		t.Errorf("no terminal: asked %q\n%s", asked, out)
	}

	out = initRun(&options{dryRun: true}, true)
	untouched("--dry-run")
	if len(asked) > 0 || !strings.Contains(out, "dots init would ask whether to adopt ~/.ssh/config (default no):\nwould adopt ~/.ssh/config:") {
		t.Errorf("--dry-run: asked %q\n%s", asked, out)
	}

	out = initRun(&options{}, true)
	untouched("answered no")
	if len(asked) != 2 || !strings.Contains(asked[0], "Adopt ~/.config/git/config? Its contents move to ~/.config/git/local.gitconfig and keep working, the managed file takes its place, and a copy is kept at ~/.config/git/config.before-dots.") {
		t.Errorf("questions: %q", asked)
	}
	if !strings.Contains(out, "~/.ssh/config: left as it is") {
		t.Errorf("answered no:\n%s", out)
	}

	answer = true
	out = initRun(&options{}, true)
	if b, _ := os.ReadFile(h(".config/git/local.gitconfig")); string(b) != gitBefore {
		t.Errorf("answered yes: local.gitconfig = %q\n%s", b, out)
	}
	if b, _ := os.ReadFile(h(".ssh/config.d/00-local.conf")); string(b) != sshBefore {
		t.Errorf("answered yes: 00-local.conf = %q\n%s", b, out)
	}
	if _, err := os.Lstat(h(".gitconfig")); err != nil {
		t.Errorf("answered yes: ~/.gitconfig not created: %v", err)
	}
}
