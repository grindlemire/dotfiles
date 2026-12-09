package adopt

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

const managedGit = `[pull]
	rebase = false
[include]
	path = ~/.config/git/identity
[include]
	path = ~/.config/git/local.gitconfig
`

// setup makes a fake home, a public source shaped like the real one (git
// config, the empty ~/.gitconfig, the ssh config and its config.d) linked
// from ~/dotfiles, and runs chezmoi init. It skips without chezmoi.
func setup(t *testing.T) (home string, cfg config.Config) {
	t.Helper()
	if _, ok := run.Look("chezmoi"); !ok {
		t.Skip("chezmoi not found on PATH or in $DOT_CHEZMOI")
	}
	home = runtest.FakeHome(t)
	real := filepath.Join(filepath.Dir(home), "code", "dots")
	clone := filepath.Join(home, "dotfiles")
	src := filepath.Join(real, "home")
	runtest.Write(t, filepath.Join(real, ".chezmoiroot"), "home\n")
	runtest.Write(t, filepath.Join(src, ".chezmoi.toml.tmpl"), "mode = \"symlink\"\n")
	runtest.Write(t, filepath.Join(src, "dot_config/git/config"), managedGit)
	runtest.Write(t, filepath.Join(src, "create_empty_dot_gitconfig"), "")
	runtest.Write(t, filepath.Join(src, "private_dot_ssh/config.tmpl"), "Include ~/.ssh/config.d/*.conf\n# from {{ .chezmoi.sourceDir | base }}\n")
	runtest.Write(t, filepath.Join(src, "private_dot_ssh/private_config.d/dot_keep"), "")
	runtest.Write(t, filepath.Join(src, "dot_zshrc"), "source ~/.config/zsh/*.zsh\n")
	runtest.Must(t, os.Symlink(real, clone))

	cfg = config.Defaults("acme")
	cfg.PublicDir = clone
	cfg.PrivateDir = filepath.Join(home, "dotfiles-private") // not cloned
	c := apply.NewChezmoi(cfg, cfg.PublicRepo(), true)
	if err := c.Stream("init", "--no-tty"); err != nil {
		t.Fatal(err)
	}
	return home, cfg
}

// usersConfigs writes the git and ssh configs a distro (or the user) made
// before dots.
func usersConfigs(t *testing.T, home string) {
	t.Helper()
	runtest.Write(t, filepath.Join(home, ".config/git/config"), gitBefore)
	runtest.Write(t, filepath.Join(home, ".config/git/extra.gitconfig"), "[core]\n\teditor = vi\n")
	runtest.Must(t, os.MkdirAll(filepath.Join(home, ".ssh"), 0o700))
	runtest.Must(t, os.WriteFile(filepath.Join(home, ".ssh/config"), []byte(sshBefore), 0o600))
}

const (
	gitBefore = "[user]\n\tname = Me\n[include]\n\tpath = extra.gitconfig\n"
	sshBefore = "Host box1\n  User me\n"
)

func applyRun(t *testing.T, cfg config.Config, opts apply.Options) string {
	t.Helper()
	var out strings.Builder
	opts.Out = &out
	if _, err := apply.Run(cfg, opts); err != nil {
		t.Fatalf("apply: %v\n%s", err, out.String())
	}
	return out.String()
}

func adoptRun(cfg config.Config, dryRun bool, paths ...string) (string, error) {
	var out strings.Builder
	err := Run(cfg, paths, dryRun, ui.New(&out))
	return out.String(), err
}

func readIs(t *testing.T, p, want string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil || string(b) != want {
		t.Errorf("%s = %q, %v; want %q", config.Collapse(p), b, err, want)
	}
}

func modeIs(t *testing.T, p string, want fs.FileMode) {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != want {
		t.Errorf("%s: mode %v, %v; want %04o", config.Collapse(p), fi.Mode().Perm(), err, want)
	}
}

func missing(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Lstat(p); !os.IsNotExist(err) {
		t.Errorf("%s exists", config.Collapse(p))
	}
}

func TestAdoptGitAndSSH(t *testing.T) {
	home, cfg := setup(t)
	h := func(p string) string { return filepath.Join(home, p) }
	usersConfigs(t, home)

	// The safe apply skips both, hints at adopt, and holds ~/.gitconfig back.
	out := applyRun(t, cfg, apply.Options{})
	for _, want := range []string{
		"! ~/.config/git/config is already there and isn't from dots, so dots leaves it alone\n              fix: dots adopt ~/.config/git/config (keeps its settings)\n",
		"! ~/.ssh/config is already there and isn't from dots, so dots leaves it alone\n              fix: dots adopt ~/.ssh/config (keeps its settings)\n",
		"· ~/.gitconfig waits for ~/.config/git/config: it would split git config --global writes away from the existing ~/.config/git/config\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("apply output lacks %q:\n%s", want, out)
		}
	}
	missing(t, h(".gitconfig"))
	modeIs(t, h(".ssh/config.d"), 0o700)

	// --dry-run says what it would do and changes nothing.
	before := snapshot(t, home)
	out, err := adoptRun(cfg, true, "~/.config/git/config", "~/.ssh/config")
	if err != nil {
		t.Fatalf("dry run: %v\n%s", err, out)
	}
	if after := snapshot(t, home); !reflect.DeepEqual(before, after) {
		t.Fatalf("dry run changed the home folder:\n%s", diffSnap(before, after))
	}
	for _, want := range []string{
		"  Adopt     · would adopt ~/.config/git/config:\n" +
			"              copy it to ~/.config/git/config.before-dots\n" +
			"              move its contents to ~/.config/git/local.gitconfig (mode 0644)",
		"              create ~/.gitconfig\n",
		"move its contents to ~/.ssh/config.d/00-local.conf (mode 0600): the managed ssh config includes it first",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("dry run output lacks %q:\n%s", want, out)
		}
	}

	out, err = adoptRun(cfg, false, "~/.config/git/config", "~/.ssh/config")
	if err != nil {
		t.Fatalf("adopt: %v\n%s", err, out)
	}
	if !strings.Contains(out, "  Adopt     ✓ adopted ~/.config/git/config\n              its contents are now in ~/.config/git/local.gitconfig") ||
		!strings.Contains(out, "the original is kept at ~/.ssh/config.before-dots") {
		t.Errorf("adopt output:\n%s", out)
	}
	// Contents moved, copies kept, modes right.
	readIs(t, h(".config/git/local.gitconfig"), gitBefore)
	readIs(t, h(".config/git/config.before-dots"), gitBefore)
	modeIs(t, h(".config/git/local.gitconfig"), 0o644)
	readIs(t, h(".ssh/config.d/00-local.conf"), sshBefore)
	readIs(t, h(".ssh/config.before-dots"), sshBefore)
	modeIs(t, h(".ssh/config.d/00-local.conf"), 0o600)
	modeIs(t, h(".ssh/config.d"), 0o700)
	// The managed files are in place.
	if d, err := os.Readlink(h(".config/git/config")); err != nil || d != filepath.Join(cfg.PublicDir, "home/dot_config/git/config") {
		t.Errorf("~/.config/git/config: link %q, %v", d, err)
	}
	if b, _ := os.ReadFile(h(".ssh/config")); !strings.HasPrefix(string(b), "Include ~/.ssh/config.d/*.conf\n") || !apply.IsRegular(h(".ssh/config")) {
		t.Errorf("~/.ssh/config = %q", b)
	}
	readIs(t, h(".gitconfig"), "")

	// git still sees the user's settings, the relative include too, and a
	// --global write lands in ~/.gitconfig, not in the repo's file.
	// (Reads go through the whole chain, as git commands do; home isn't a
	// repo.)
	if _, err := exec.LookPath("git"); err == nil {
		if got := runtest.Git(t, home, "config", "--get", "user.name"); got != "Me" {
			t.Errorf("user.name = %q", got)
		}
		if got := runtest.Git(t, home, "config", "--get", "core.editor"); got != "vi" {
			t.Errorf("core.editor (relative include) = %q", got)
		}
		runtest.Git(t, home, "config", "--global", "acme.x", "1")
		readIs(t, filepath.Join(cfg.PublicDir, "home/dot_config/git/config"), managedGit)
		readIs(t, h(".gitconfig"), "[acme]\n\tx = 1\n")
	}

	// Nothing is skipped any more.
	if out := applyRun(t, cfg, apply.Options{}); strings.Contains(out, "leaves it alone") {
		t.Errorf("apply after adopt still skips:\n%s", out)
	}
}

func TestAdoptRefusals(t *testing.T) {
	home, cfg := setup(t)
	h := func(p string) string { return filepath.Join(home, p) }
	usersConfigs(t, home)
	runtest.Write(t, h(".zshrc"), "mine\n")
	refused := func(path, want string) {
		t.Helper()
		before := snapshot(t, home)
		out, err := adoptRun(cfg, false, path)
		if err == nil || !strings.Contains(out, "! not adopted: "+want) {
			t.Errorf("adopt %s: err %v; output lacks %q:\n%s", path, err, want, out)
		}
		if after := snapshot(t, home); !reflect.DeepEqual(before, after) {
			t.Errorf("refused adopt %s changed the home folder:\n%s", path, diffSnap(before, after))
		}
	}

	refused("~/.zshrc", "~/.zshrc: adopt only knows ~/.config/git/config and ~/.ssh/config (their contents move to a local file the managed config includes); dots apply --force ~/.zshrc replaces a file outright, without keeping a copy")

	runtest.Write(t, h(".config/git/local.gitconfig"), "[alias]\n")
	refused("~/.config/git/config", "~/.config/git/local.gitconfig already exists; merge ~/.config/git/config into it by hand or move it aside, then run dots adopt ~/.config/git/config again")

	runtest.Write(t, h(".ssh/config.before-dots"), "older\n")
	refused("~/.ssh/config", "~/.ssh/config.before-dots already exists; move it somewhere else first")
	readIs(t, h(".ssh/config"), sshBefore)

	// Not foreign: dots' own link (after the user's file was moved away).
	runtest.Must(t, os.Rename(h(".config/git/config"), h("git-config-saved")))
	refused("~/.config/git/config", "~/.config/git/config doesn't exist; dots apply creates it")
	applyRun(t, cfg, apply.Options{})
	refused("~/.config/git/config", "~/.config/git/config is a link, not a file")
	// A copy dots wrote (the rendered ssh config) isn't foreign either.
	runtest.Must(t, os.Remove(h(".ssh/config.before-dots")))
	runtest.Must(t, os.Remove(h(".ssh/config")))
	applyRun(t, cfg, apply.Options{})
	refused("~/.ssh/config", "~/.ssh/config isn't skipped: dots already manages it")
}

// TestAdoptRestoresOnFailure: chezmoi removes the target and then fails;
// adopt puts the original back and removes the copies it made.
func TestAdoptRestoresOnFailure(t *testing.T) {
	home, cfg := setup(t)
	h := func(p string) string { return filepath.Join(home, p) }
	usersConfigs(t, home)
	runtest.Must(t, os.Remove(h(".config/git/extra.gitconfig")))
	runtest.Must(t, os.RemoveAll(h(".ssh")))
	real, _ := run.Look("chezmoi")
	fake := filepath.Join(filepath.Dir(home), "bin", "chezmoi")
	runtest.Write(t, fake, fmt.Sprintf("#!/bin/sh\nfor a; do [ \"$a\" = apply ] && { rm -f %q; echo boom >&2; exit 1; }; done\nexec %q \"$@\"\n",
		h(".config/git/config"), real))
	runtest.Must(t, os.Chmod(fake, 0o755))
	t.Setenv("DOT_CHEZMOI", fake)

	before := snapshot(t, home)
	out, err := adoptRun(cfg, false, "~/.config/git/config")
	if err == nil || !strings.Contains(out, "✗ not adopted: applying ~/.config/git/config failed, so it was put back as it was") {
		t.Errorf("err %v, output:\n%s", err, out)
	}
	if after := snapshot(t, home); !reflect.DeepEqual(before, after) {
		t.Errorf("failed adopt left changes:\n%s", diffSnap(before, after))
	}
	readIs(t, h(".config/git/config"), gitBefore)
}

// snapshot records every entry under root: type, mode, link destination or
// a hash of the content. chezmoi's state and the repo are left out.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	snap := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if strings.HasSuffix(p, ".boltdb") || strings.HasPrefix(rel, "dotfiles") || strings.HasPrefix(rel, ".cache") {
			return nil
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			dest, _ := os.Readlink(p)
			snap[rel] = "link " + dest
		case d.IsDir():
			snap[rel] = fmt.Sprintf("dir %v", fi.Mode().Perm())
		default:
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			snap[rel] = fmt.Sprintf("file %v %x", fi.Mode().Perm(), sha256.Sum256(b))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func diffSnap(a, b map[string]string) string {
	var lines []string
	for k, v := range a {
		if b[k] != v {
			lines = append(lines, fmt.Sprintf("%s: %q -> %q", k, v, b[k]))
		}
	}
	for k, v := range b {
		if _, ok := a[k]; !ok {
			lines = append(lines, fmt.Sprintf("%s: new %q", k, v))
		}
	}
	return strings.Join(lines, "\n")
}
