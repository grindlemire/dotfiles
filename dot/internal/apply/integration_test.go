package apply

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// TestApplyWithChezmoi runs the safe apply against a real chezmoi binary
// ($DOT_CHEZMOI or chezmoi on PATH) and a tiny fixture source.
func TestApplyWithChezmoi(t *testing.T) {
	if _, ok := run.Look("chezmoi"); !ok {
		t.Skip("chezmoi not found on PATH or in $DOT_CHEZMOI")
	}
	home := fakeHome(t)
	real := filepath.Join(filepath.Dir(home), "code", "dots")
	clone := filepath.Join(home, "dotfiles") // a symlink to the real clone, like on the Mac
	src := filepath.Join(real, "home")
	write(t, filepath.Join(real, ".chezmoiroot"), "home\n")
	write(t, filepath.Join(src, ".chezmoi.toml.tmpl"), `{{- $gui := promptBoolOnce . "gui" "gui" -}}
mode = "symlink"
[data]
gui = {{ $gui }}
`)
	write(t, filepath.Join(src, "dot_tmplrc.tmpl"), "gui={{ .gui }}\n") // a copied (template) file
	write(t, filepath.Join(src, "dot_config/tool/config"), "linked\n")  // symlink mode
	write(t, filepath.Join(src, "dot_plainrc"), "from the repo\n")      // the user has their own
	write(t, filepath.Join(src, "dot_samerc"), "same\n")                // the user has an identical copy
	write(t, filepath.Join(src, "dot_legacyrc"), "new\n")               // the old install script linked it
	write(t, filepath.Join(real, "legacy/old.sh"), "old\n")             // the legacy link's target
	write(t, filepath.Join(src, "modify_dot_settings"), "#!/bin/sh\n{ grep -v '^managed=1$' || true; }\necho managed=1\n")
	write(t, filepath.Join(src, "run_onchange_setup.sh"), "#!/bin/sh\necho ran >> \"$HOME/.runlog\"\n")
	must(t, os.Symlink(real, clone))

	write(t, filepath.Join(home, ".plainrc"), "mine\n")
	write(t, filepath.Join(home, ".samerc"), "same\n")
	must(t, os.Symlink(filepath.Join(clone, "legacy/old.sh"), filepath.Join(home, ".legacyrc")))
	write(t, filepath.Join(home, ".settings"), "user=1\n")

	cfg := config.Defaults("acme")
	cfg.PublicDir = clone
	cfg.PrivateDir = filepath.Join(home, "dotfiles-private") // not cloned
	c := NewChezmoi(cfg, cfg.PublicRepo(), true)
	if err := c.Stream("init", "--no-tty", "--promptBool", "gui=false"); err != nil {
		t.Fatal(err)
	}

	apply := func(opts Options) string {
		t.Helper()
		var out strings.Builder
		opts.Out = &out
		if _, err := Run(cfg, opts); err != nil {
			t.Fatalf("Run: %v\n%s", err, out.String())
		}
		return out.String()
	}
	skipLine := "! ~/.plainrc is already there and isn't from dots, so dots leaves it alone\n" +
		"              fix: dots apply --force ~/.plainrc (replaces it; move it aside first to keep a copy)\n"

	// --dry-run changes nothing.
	before := snapshot(t, home)
	out := apply(Options{DryRun: true})
	if after := snapshot(t, home); !reflect.DeepEqual(before, after) {
		t.Fatalf("dry run changed the home folder:\n%s", diffSnap(before, after))
	}
	if !strings.Contains(out, skipLine) || !strings.Contains(out, "Setup     · would run 1 setup step: setup\n") ||
		!strings.Contains(out, "Files     · would update ") || strings.Contains(out, "diff --git") {
		t.Errorf("dry run output missing the plan:\n%s", out)
	}
	// -v adds each file's changes.
	if out := apply(Options{DryRun: true, Verbose: true}); !strings.Contains(out, "diff --git") {
		t.Errorf("verbose dry run shows no changes:\n%s", out)
	}

	// Fresh apply.
	out = apply(Options{})
	if !strings.Contains(out, skipLine) {
		t.Errorf("no skip message:\n%s", out)
	}
	if !strings.Contains(out, "dotfiles-private isn't cloned") {
		t.Errorf("missing private clone not reported:\n%s", out)
	}
	linkTo := func(target, source string) {
		t.Helper()
		d, err := os.Readlink(filepath.Join(home, target))
		if err != nil || d != filepath.Join(clone, "home", source) {
			t.Errorf("%s: link %q, %v; want a link to %s", target, d, err, source)
		}
	}
	linkTo(".config/tool/config", "dot_config/tool/config")
	linkTo(".samerc", "dot_samerc")
	linkTo(".legacyrc", "dot_legacyrc")
	readIs(t, filepath.Join(home, ".plainrc"), "mine\n")
	readIs(t, filepath.Join(home, ".tmplrc"), "gui=false\n")
	readIs(t, filepath.Join(home, ".settings"), "user=1\nmanaged=1\n")
	readIs(t, filepath.Join(home, ".runlog"), "ran\n")
	readIs(t, filepath.Join(real, "legacy/old.sh"), "old\n")

	// Second apply: nothing changes and nothing alarming is printed.
	before = snapshot(t, home)
	out = apply(Options{})
	if after := snapshot(t, home); !reflect.DeepEqual(before, after) {
		t.Errorf("second apply changed the home folder:\n%s", diffSnap(before, after))
	}
	if strings.Contains(out, "updated") {
		t.Errorf("second apply output:\n%s", out)
	}
	if strings.Count(out, "leaves it alone") != 1 {
		t.Errorf("second apply should repeat only the one skip:\n%s", out)
	}

	// --force applies the skipped target.
	out = apply(Options{Force: []string{"~/.plainrc"}})
	linkTo(".plainrc", "dot_plainrc")
	if strings.Contains(out, "leaves it alone") {
		t.Errorf("forced apply still skipped:\n%s", out)
	}
}

func readIs(t *testing.T, p, want string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil || string(b) != want {
		t.Errorf("%s = %q, %v; want %q", p, b, err, want)
	}
}

// snapshot records every entry under root: type, link destination or a hash
// of the content. chezmoi's own state file is left out.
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
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			dest, _ := os.Readlink(p)
			snap[rel] = "link " + dest
		case d.IsDir():
			snap[rel] = "dir"
		default:
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			snap[rel] = fmt.Sprintf("file %x", sha256.Sum256(b))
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

// fixtureSource makes a chezmoi source at <tmp>/code/dots (home/ inside) and
// links ~/dotfiles to it, like on the Mac. files are relative to home/.
func fixtureSource(t *testing.T, home string, files map[string]string) (real, clone string) {
	t.Helper()
	real = filepath.Join(filepath.Dir(home), "code", "dots")
	clone = filepath.Join(home, "dotfiles")
	write(t, filepath.Join(real, ".chezmoiroot"), "home\n")
	write(t, filepath.Join(real, "home", ".chezmoi.toml.tmpl"), "mode = \"symlink\"\n")
	for p, body := range files {
		write(t, filepath.Join(real, "home", p), body)
	}
	must(t, os.Symlink(real, clone))
	return real, clone
}

func applyOut(t *testing.T, cfg config.Config, opts Options) string {
	t.Helper()
	var out strings.Builder
	opts.Out = &out
	if _, err := Run(cfg, opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, out.String())
	}
	return out.String()
}

func isLinkTo(t *testing.T, p, dest string) {
	t.Helper()
	if d, err := os.Readlink(p); err != nil || d != dest {
		t.Errorf("%s: link %q, %v; want a link to %s", p, d, err, dest)
	}
}

// TestApplyLeavesUserLinks: a modify_ target that is the user's link
// elsewhere is skipped, and nothing beneath a skipped folder (modify_
// targets included) is written; scripts still run.
func TestApplyLeavesUserLinks(t *testing.T) {
	if _, ok := run.Look("chezmoi"); !ok {
		t.Skip("chezmoi not found on PATH or in $DOT_CHEZMOI")
	}
	home := fakeHome(t)
	modify := "#!/bin/sh\n{ grep -v '^managed=1$' || true; }\necho managed=1\n"
	_, clone := fixtureSource(t, home, map[string]string{
		"modify_dot_shared.json":          modify,
		"dot_claude/modify_settings.json": modify,
		"dot_claude/CLAUDE.md":            "repo\n",
		"run_onchange_setup.sh":           "#!/bin/sh\necho ran >> \"$HOME/.runlog\"\n",
	})
	// ~/.shared.json is a link to a synced file; ~/.claude to a synced folder.
	shared := filepath.Join(home, "Dropbox/shared.json")
	write(t, shared, "user=1\n")
	must(t, os.Symlink(shared, filepath.Join(home, ".shared.json")))
	synced := filepath.Join(home, "Sync/claude")
	write(t, filepath.Join(synced, "settings.json"), "user=1\n")
	must(t, os.Symlink(synced, filepath.Join(home, ".claude")))

	cfg := config.Defaults("acme")
	cfg.PublicDir = clone
	cfg.PrivateDir = filepath.Join(home, "dotfiles-private")
	c := NewChezmoi(cfg, cfg.PublicRepo(), true)
	if err := c.Stream("init", "--no-tty"); err != nil {
		t.Fatal(err)
	}

	out := applyOut(t, cfg, Options{})
	linkSkip := "! ~/.shared.json is a link to ~/Dropbox/shared.json, outside the dotfiles, so dots leaves it alone\n" +
		"              fix: dots apply --force ~/.shared.json (replaces the link with a file)\n"
	for _, want := range []string{linkSkip, OwnFileSkip(filepath.Join(home, ".claude")).Text, "· 2 more files inside the folders above"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	isLinkTo(t, filepath.Join(home, ".shared.json"), shared)
	readIs(t, shared, "user=1\n")
	isLinkTo(t, filepath.Join(home, ".claude"), synced)
	readIs(t, filepath.Join(synced, "settings.json"), "user=1\n")
	if _, err := os.Lstat(filepath.Join(synced, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Error("a file was written into the skipped folder")
	}
	readIs(t, filepath.Join(home, ".runlog"), "ran\n")

	// --force replaces the link with a file and leaves the synced file alone.
	out = applyOut(t, cfg, Options{Force: []string{"~/.shared.json"}})
	if fi, err := os.Lstat(filepath.Join(home, ".shared.json")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("forced: ~/.shared.json is not a file (%v):\n%s", err, out)
	}
	readIs(t, filepath.Join(home, ".shared.json"), "user=1\nmanaged=1\n")
	readIs(t, shared, "user=1\n")
}

// TestForeignChezmoi: chezmoi's default config and state already belong to
// another chezmoi source.
func TestForeignChezmoi(t *testing.T) {
	cz, ok := run.Look("chezmoi")
	if !ok {
		t.Skip("chezmoi not found on PATH or in $DOT_CHEZMOI")
	}
	home := fakeHome(t)
	real, clone := fixtureSource(t, home, map[string]string{
		"dot_zshrc": "from dot\n",
		"dot_newrc": "new\n",
	})
	cfg := config.Defaults("acme")
	cfg.PublicDir = clone
	cfg.PrivateDir = filepath.Join(home, "dotfiles-private")
	chezmoiToml := config.PublicChezmoiConfig()

	// No chezmoi config yet: fine.
	if err := CheckPublicChezmoi(cfg); err != nil {
		t.Fatalf("no config: %v", err)
	}

	// Another chezmoi setup, with chezmoi's default source, wrote ~/.zshrc
	// as a real file; the user has edited it since.
	other := config.DefaultChezmoiSource()
	write(t, filepath.Join(other, "dot_zshrc"), "from the other setup\n")
	write(t, chezmoiToml, "[data]\n  email = \"me@example.com\"\n")
	if err := (run.Runner{}).Run(cz, "apply", "--force", "--no-tty"); err != nil {
		t.Fatal(err)
	}
	readIs(t, filepath.Join(home, ".zshrc"), "from the other setup\n")
	write(t, filepath.Join(home, ".zshrc"), "from the other setup\nmine\n")

	var fe *ForeignChezmoiError
	err := CheckPublicChezmoi(cfg)
	if !errors.As(err, &fe) || fe.Named || fe.Source != other {
		t.Fatalf("config for chezmoi's default source: %v", err)
	}
	for _, want := range []string{"~/.config/chezmoi/chezmoi.toml belongs to another chezmoi setup", "mv ~/.config/chezmoi ~/.config/chezmoi.old", "dots init --force", "sourceDir = \"" + clone + "\""} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message lacks %q:\n%v", want, err)
		}
	}

	// A config naming another source is refused; one naming the repo (by its
	// real path, or with ~) is fine.
	for body, ok := range map[string]bool{
		"sourceDir = \"~/elsewhere\"\n":        false,
		"sourceDir = '" + real + "'\n[data]\n": true,
		"sourcedir = \"~/dotfiles\"\n":         true,
		"[data]\nsourceDir = \"~/dotfiles\"\n": false, // not top level: chezmoi's default applies
	} {
		write(t, chezmoiToml, body)
		if err := CheckPublicChezmoi(cfg); (err == nil) != ok {
			t.Errorf("%q: err = %v, want ok=%v", body, err, ok)
		}
	}
	// No sourceDir and no default source folder: dots' own config.
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "empty"))
	write(t, chezmoiToml, "mode = \"symlink\"\n")
	if err := CheckPublicChezmoi(cfg); err != nil {
		t.Errorf("dots' own config refused: %v", err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	// The user moved the old config aside but kept the state: ~/.zshrc has
	// the other setup's entry-state record, but changed content, so it is
	// skipped; the new file is applied.
	must(t, os.Remove(chezmoiToml))
	c := NewChezmoi(cfg, cfg.PublicRepo(), true)
	if err := c.Stream("init", "--no-tty"); err != nil {
		t.Fatal(err)
	}
	written, err := c.Written()
	if err != nil || written[filepath.Join(home, ".zshrc")].Type != "file" {
		t.Fatalf("expected the other setup's record for ~/.zshrc: %v %v", written, err)
	}
	out := applyOut(t, cfg, Options{})
	if !strings.Contains(out, OwnFileSkip(filepath.Join(home, ".zshrc")).Text) {
		t.Errorf("~/.zshrc not skipped:\n%s", out)
	}
	readIs(t, filepath.Join(home, ".zshrc"), "from the other setup\nmine\n")
	isLinkTo(t, filepath.Join(home, ".newrc"), filepath.Join(clone, "home", "dot_newrc"))

	// --force for dots init moves config and state aside, never over an
	// earlier copy.
	state := config.PublicChezmoiState()
	var out2 strings.Builder
	if err := MovePublicChezmoiAside(false, ui.New(&out2)); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{chezmoiToml, state} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s still there", p)
		}
		if _, err := os.Lstat(p + ".before-dots"); err != nil {
			t.Errorf("%s.before-dots: %v", p, err)
		}
	}
	write(t, chezmoiToml, "x = 1\n")
	if err := MovePublicChezmoiAside(false, ui.New(&out2)); err == nil {
		t.Error("moved over an earlier .before-dots")
	}
	readIs(t, chezmoiToml, "x = 1\n")
}

// TestScriptsRunAfterAllFiles: a public script that reads a private file sees
// it applied. dots applies every source's files before any source's scripts,
// as 20-mise.sh's mise install reads the private mise conf.d.
func TestScriptsRunAfterAllFiles(t *testing.T) {
	if _, ok := run.Look("chezmoi"); !ok {
		t.Skip("chezmoi not found on PATH or in $DOT_CHEZMOI")
	}
	home := fakeHome(t)
	_, clone := fixtureSource(t, home, map[string]string{
		"run_onchange_after_read.sh": "#!/bin/sh\ncat \"$HOME/.private-tool.toml\" >> \"$HOME/.seen\"\n",
	})
	private := filepath.Join(home, "dotfiles-private")
	write(t, filepath.Join(private, ".chezmoiroot"), "home\n")
	write(t, filepath.Join(private, "home", ".chezmoi.toml.tmpl"), "mode = \"symlink\"\n")
	write(t, filepath.Join(private, "home", "dot_private-tool.toml"), "private=1\n")

	cfg := config.Defaults("acme")
	cfg.PublicDir = clone
	cfg.PrivateDir = private
	for _, repo := range cfg.Repos() {
		if err := NewChezmoi(cfg, repo, true).Stream("init", "--no-tty"); err != nil {
			t.Fatal(err)
		}
	}
	out := applyOut(t, cfg, Options{})
	readIs(t, filepath.Join(home, ".seen"), "private=1\n")
	if !strings.Contains(out, "Files     ✓ 1 updated: ~/.private-tool.toml\n") {
		t.Errorf("want the private file updated:\n%s", out)
	}
}
