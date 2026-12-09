package initcmd

import (
	"fmt"
	"io"
	"os"
	"os/exec"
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

	oldTerm, oldConfirm := run.StdinIsTerminal, confirm
	t.Cleanup(func() { run.StdinIsTerminal, confirm = oldTerm, oldConfirm })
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
		run.StdinIsTerminal = func() bool { return tty }
		asked = nil
		out, err := captureStdout(t, func() error {
			if _, failed := applySources(o, cfg, []config.Repo{cfg.PublicRepo()}, false); failed {
				return fmt.Errorf("failed")
			}
			return nil
		})
		if err != nil {
			t.Fatalf("applySources: %v\n%s", err, out)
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
	if len(asked) > 0 || !strings.Contains(out, "· ~/.ssh/config not adopted (--yes never adopts)\n              dots adopt ~/.ssh/config keeps its settings") {
		t.Errorf("--yes: asked %q\n%s", asked, out)
	}
	if !strings.Contains(out, "fix: dots adopt ~/.config/git/config (keeps its settings)") {
		t.Errorf("--yes: no adopt hint on the skip line:\n%s", out)
	}

	out = initRun(&options{}, false)
	untouched("no terminal")
	if len(asked) > 0 || !strings.Contains(out, "~/.config/git/config not adopted (no terminal to ask)") {
		t.Errorf("no terminal: asked %q\n%s", asked, out)
	}

	out = initRun(&options{dryRun: true}, true)
	untouched("--dry-run")
	if len(asked) > 0 || !strings.Contains(out, "? would ask whether to adopt ~/.ssh/config (default no)\n            · would adopt ~/.ssh/config:\n") {
		t.Errorf("--dry-run: asked %q\n%s", asked, out)
	}

	out = initRun(&options{}, true)
	untouched("answered no")
	if len(asked) != 2 || !strings.Contains(asked[0], "Adopt ~/.config/git/config? Its contents move to ~/.config/git/local.gitconfig and keep working, the managed file takes its place, and a copy is kept at ~/.config/git/config.before-dots.") {
		t.Errorf("questions: %q", asked)
	}
	if !strings.Contains(out, "· ~/.ssh/config left as it is") {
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

// toolsPath limits PATH to chezmoi, git and a stub mise (dots init would
// otherwise install mise), so nothing from the real machine (gh, op, claude)
// is found. It skips the test without chezmoi.
func toolsPath(t *testing.T) {
	t.Helper()
	cz, ok := run.Look("chezmoi")
	if !ok {
		t.Skip("chezmoi not found on PATH or in $DOT_CHEZMOI")
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	stub := t.TempDir()
	runtest.Must(t, os.WriteFile(filepath.Join(stub, "mise"), []byte("#!/bin/sh\nexit 0\n"), 0o755))
	t.Setenv("PATH", strings.Join([]string{filepath.Dir(cz), stub, filepath.Dir(gitPath), "/usr/bin", "/bin"}, string(os.PathListSeparator)))
	t.Setenv("DOT_MISE", "")
}

// fakeTerminal makes dots see a terminal on stdin and answers every adopt
// question with answer, recording the questions.
func fakeTerminal(t *testing.T, answer bool) *[]string {
	t.Helper()
	oldTerm, oldConfirm := run.StdinIsTerminal, confirm
	t.Cleanup(func() { run.StdinIsTerminal, confirm = oldTerm, oldConfirm })
	run.StdinIsTerminal = func() bool { return true }
	asked := &[]string{}
	confirm = func(q string, def bool) bool {
		*asked = append(*asked, q)
		return answer
	}
	return asked
}

// TestInitAsksWithStdoutPiped: dots init 2>&1 | tee log. stdout is a pipe,
// stdin is still the terminal the answers come from, so the whole init flow
// asks about adopting each skipped config.
func TestInitAsksWithStdoutPiped(t *testing.T) {
	home := runtest.FakeHome(t)
	toolsPath(t)
	h := func(p string) string { return filepath.Join(home, p) }
	remote := runtest.NewRemote(t)
	remote.Commit(t, ".chezmoiroot", "home\n")
	remote.Commit(t, "home/.chezmoi.toml.tmpl", `{{- $gui := promptBoolOnce . "gui" "gui" -}}
{{- $profile := promptStringOnce . "profile" "profile" -}}
mode = "symlink"
`)
	remote.Commit(t, "home/dot_config/git/config", "[include]\n\tpath = ~/.config/git/local.gitconfig\n")
	remote.Commit(t, "home/create_empty_dot_gitconfig", "")
	remote.Commit(t, "home/private_dot_ssh/config.tmpl", "Include ~/.ssh/config.d/*.conf\n")
	runtest.Write(t, h(".config/git/config"), "[user]\n\tname = Me\n")
	runtest.Must(t, os.MkdirAll(h(".ssh"), 0o700))
	runtest.Must(t, os.WriteFile(h(".ssh/config"), []byte("Host box1\n"), 0o600))

	asked := fakeTerminal(t, false)
	code := 0
	out, _ := captureStdout(t, func() error {
		code = Main([]string{"acme", "--gui=false", "--no-private", "--public-remote", remote.Bare})
		return nil
	})
	if code != 0 {
		t.Fatalf("dots init exited %d\n%s", code, out)
	}
	if len(*asked) != 2 || !strings.HasPrefix((*asked)[0], "Adopt ~/.config/git/config?") || !strings.HasPrefix((*asked)[1], "Adopt ~/.ssh/config?") {
		t.Errorf("questions: %q\n%s", *asked, out)
	}
	for _, want := range []string{
		"fix: dots adopt ~/.config/git/config (keeps its settings)",
		"~/.config/git/config left as it is",
		"~/.ssh/config left as it is",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// TestInitAdoptsDespiteFailingScript: a failing run_ script doesn't stop dots
// init from offering to adopt (the files were applied; scripts run after
// every source's files), but init still exits 1.
func TestInitAdoptsDespiteFailingScript(t *testing.T) {
	home := runtest.FakeHome(t)
	toolsPath(t)
	t.Setenv("TMPDIR", t.TempDir()) // chezmoi writes its scripts there
	remote := runtest.NewRemote(t)
	remote.Commit(t, ".chezmoiroot", "home\n")
	remote.Commit(t, "home/.chezmoi.toml.tmpl", "mode = \"symlink\"\n")
	remote.Commit(t, "home/dot_config/git/config", "[pull]\n\tff = only\n")
	remote.Commit(t, "home/run_after_fail.sh", "#!/bin/sh\necho script-ran\nexit 3\n")
	runtest.Write(t, filepath.Join(home, ".config/git/config"), "[user]\n\tname = Me\n")

	asked := fakeTerminal(t, true)
	code := 0
	out, _ := captureStdout(t, func() error {
		code = Main([]string{"acme", "--gui=false", "--no-private", "--public-remote", remote.Bare})
		return nil
	})
	if code != 1 {
		t.Fatalf("dots init exited %d, want 1\n%s", code, out)
	}
	if len(*asked) != 1 || !strings.HasPrefix((*asked)[0], "Adopt ~/.config/git/config?") {
		t.Errorf("questions: %q\n%s", *asked, out)
	}
	adopted, ran := strings.Index(out, "✓ adopted ~/.config/git/config\n"), strings.Index(out, "script-ran")
	if adopted < 0 || ran < 0 || adopted > ran {
		t.Errorf("want the adopt, then the script:\n%s", out)
	}
}
