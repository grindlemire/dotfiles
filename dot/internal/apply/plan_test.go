package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// fakeHome points HOME and the XDG folders at a temp dir and returns it
// (symlinks resolved, so paths compare equal on macOS).
func fakeHome(t *testing.T) string {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("DOTS_CONFIG", "")
	return home
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestParseStatus(t *testing.T) {
	out := " R /h/.chezmoiscripts/a.sh\nMM /h/.zshrc\n A /h/dir with space/x\n\n"
	got := parseStatus(out)
	want := []StatusLine{
		{' ', 'R', "/h/.chezmoiscripts/a.sh"},
		{'M', 'M', "/h/.zshrc"},
		{' ', 'A', "/h/dir with space/x"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseStatus = %q, want %q", got, want)
	}
}

func TestDecide(t *testing.T) {
	home := fakeHome(t)
	repo := filepath.Join(filepath.Dir(home), "repo")
	src := filepath.Join(repo, "home")
	h := func(p string) string { return filepath.Join(home, p) }
	s := func(p string) string { return filepath.Join(src, p) }

	write(t, s("dot_new"), "new\n")
	write(t, s("dot_mine"), "repo\n")
	write(t, h(".mine"), "mine\n") // a real file of the user's
	write(t, s("dot_same"), "same\n")
	write(t, h(".same"), "same\n") // real file, identical to the source
	write(t, s("dot_legacy"), "l\n")
	write(t, filepath.Join(repo, "legacy.sh"), "old\n")
	must(t, os.Symlink(filepath.Join(repo, "legacy.sh"), h(".legacy")))
	write(t, s("dot_written"), "w\n")
	write(t, h(".written"), "chezmoi wrote this\n")
	write(t, s("dot_edited"), "e\n")
	write(t, h(".edited"), "chezmoi wrote this, then the user edited it\n")
	write(t, s("dot_tmpl.tmpl"), "{{ .x }}\n")
	write(t, h(".tmpl"), "rendered\n")
	// symlink_ sources: a real file identical to the link's destination is
	// fine; a different one is the user's.
	write(t, filepath.Join(repo, "shared/tool.lua"), "same lua\n")
	write(t, s("symlink_dot_slink.tmpl"), "{{ .dest }}\n")
	write(t, h(".slink"), "same lua\n")
	write(t, s("symlink_dot_slinkdiff.tmpl"), "{{ .dest }}\n")
	write(t, h(".slinkdiff"), "my lua\n")
	write(t, s("dot_foreign"), "f\n")
	write(t, h("elsewhere"), "x")
	must(t, os.Symlink(h("elsewhere"), h(".foreign")))
	must(t, os.MkdirAll(s("dot_config/tool"), 0o755))
	write(t, s("dot_config/tool/conf"), "c\n")
	must(t, os.MkdirAll(h(".config"), 0o755))
	write(t, h(".config/tool"), "a file where the source has a folder")
	must(t, os.MkdirAll(s("dot_ssh"), 0o755))
	must(t, os.MkdirAll(h(".ssh"), 0o755)) // existing real folder: fine
	must(t, os.MkdirAll(s("exact_dot_exact"), 0o755))
	must(t, os.MkdirAll(h(".exact"), 0o755))
	write(t, s("modify_dot_settings"), "#!/bin/sh\ncat\n")
	write(t, h(".settings"), "user content\n")
	write(t, s("run_onchange_setup.sh"), "#!/bin/sh\n")
	write(t, s("dot_forced"), "f\n")
	write(t, h(".forced"), "mine\n")
	write(t, s("dot_stale"), "s\n")
	write(t, h(".stale"), "changed since chezmoi wrote it\n") // record says otherwise
	write(t, s("dot_wlink"), "x\n")
	must(t, os.Symlink("/elsewhere/old", h(".wlink"))) // a link chezmoi wrote, unchanged
	// modify_ target that is a link to a file outside the repos.
	write(t, s("modify_dot_shared"), "#!/bin/sh\ncat\n")
	write(t, h("Sync/shared"), "x")
	must(t, os.Symlink(h("Sync/shared"), h(".shared")))
	// modify_ target that is a legacy link into the repo: fine.
	write(t, s("modify_dot_legacymod"), "#!/bin/sh\ncat\n")
	must(t, os.Symlink(filepath.Join(repo, "legacy.sh"), h(".legacymod")))
	// A folder that is the user's link elsewhere, with a modify_ target and
	// a script beneath it in the source.
	must(t, os.MkdirAll(s("dot_linked"), 0o755))
	write(t, s("dot_linked/modify_settings"), "#!/bin/sh\ncat\n")
	write(t, h("Sync/linked/settings"), "user\n")
	must(t, os.Symlink(h("Sync/linked"), h(".linked")))

	managed := map[string]Managed{}
	add := func(target, source string) { managed[h(target)] = Managed{h(target), s(source)} }
	add(".new", "dot_new")
	add(".mine", "dot_mine")
	add(".same", "dot_same")
	add(".legacy", "dot_legacy")
	add(".written", "dot_written")
	add(".edited", "dot_edited")
	add(".tmpl", "dot_tmpl.tmpl")
	add(".slink", "symlink_dot_slink.tmpl")
	add(".slinkdiff", "symlink_dot_slinkdiff.tmpl")
	add(".foreign", "dot_foreign")
	add(".config/tool", "dot_config/tool")
	add(".config/tool/conf", "dot_config/tool/conf")
	add(".ssh", "dot_ssh")
	add(".exact", "exact_dot_exact")
	add(".settings", "modify_dot_settings")
	add("setup.sh", "run_onchange_setup.sh")
	add(".forced", "dot_forced")
	add(".stale", "dot_stale")
	add(".wlink", "dot_wlink")
	add(".shared", "modify_dot_shared")
	add(".legacymod", "modify_dot_legacymod")
	add(".linked", "dot_linked")
	add(".linked/settings", "dot_linked/modify_settings")

	status := []StatusLine{
		{' ', 'R', h("setup.sh")},
		{' ', 'A', h(".new")},
		{' ', 'M', h(".mine")},
		{' ', 'M', h(".same")},
		{' ', 'M', h(".legacy")},
		{' ', 'M', h(".written")},
		{'M', 'M', h(".edited")},
		{' ', 'M', h(".tmpl")},
		{' ', 'M', h(".slink")},
		{' ', 'M', h(".slinkdiff")},
		{' ', 'M', h(".foreign")},
		{' ', 'M', h(".config/tool")},
		{' ', 'A', h(".config/tool/conf")},
		{' ', 'M', h(".ssh")},
		{' ', 'M', h(".exact")},
		{' ', 'M', h(".settings")},
		{' ', 'M', h(".forced")},
		{' ', 'M', h(".stale")},
		{' ', 'M', h(".wlink")},
		{' ', 'M', h(".shared")},
		{' ', 'M', h(".legacymod")},
		{' ', 'M', h(".linked")},
		{' ', 'M', h(".linked/settings")},
	}
	sum := func(s string) string {
		b := sha256.Sum256([]byte(s))
		return hex.EncodeToString(b[:])
	}
	p := &Plan{}
	decide(p, planInput{
		status:  status,
		managed: managed,
		written: map[string]EntryState{
			h(".written"): {Type: "file", ContentsSHA256: sum("chezmoi wrote this\n")},
			h(".edited"):  {Type: "file", ContentsSHA256: sum("chezmoi wrote this\n")},
			h(".stale"):   {Type: "file", ContentsSHA256: sum("what chezmoi wrote\n")},
			h(".wlink"):   {Type: "symlink", ContentsSHA256: sum("/elsewhere/old")},
		},
		force: map[string]bool{h(".forced"): true},
		repos: fsx.NewRepos(repo),
		home:  home,
		intended: func(target string) ([]byte, bool) {
			switch target {
			case h(".tmpl"):
				return []byte("rendered"), true
			case h(".slink"), h(".slinkdiff"):
				return []byte(filepath.Join(repo, "shared/tool.lua") + "\n"), true
			}
			return nil, false
		},
	})
	var applied []string
	for _, st := range p.Steps {
		applied = append(applied, config.Collapse(st.Target))
	}
	wantApplied := []string{"~/setup.sh", "~/.new", "~/.same", "~/.legacy", "~/.written", "~/.tmpl", "~/.slink", "~/.ssh", "~/.settings", "~/.forced", "~/.wlink", "~/.legacymod"}
	if !reflect.DeepEqual(applied, wantApplied) {
		t.Errorf("applied:\n got %v\nwant %v", applied, wantApplied)
	}
	var skipped []string
	for _, sk := range p.Skips {
		skipped = append(skipped, config.Collapse(sk))
	}
	wantSkipped := []string{"~/.mine", "~/.edited", "~/.slinkdiff", "~/.foreign", "~/.config/tool", "~/.exact", "~/.stale", "~/.shared", "~/.linked"}
	if !reflect.DeepEqual(skipped, wantSkipped) {
		t.Errorf("skipped:\n got %v\nwant %v", skipped, wantSkipped)
	}
	if want := []string{h(".config/tool/conf"), h(".linked/settings")}; !reflect.DeepEqual(p.Hidden, want) {
		t.Errorf("hidden = %v, want the children of the skipped folders %v", p.Hidden, want)
	}
	if c, sc := p.Counts(); c != 9 || sc != 3 {
		t.Errorf("Counts = %d, %d; want 9, 3", c, sc)
	}
	wantLine := "skip: ~/.shared is a link to ~/Sync/shared, outside the dotfiles; dots apply --force ~/.shared would replace the link with a file"
	if got := p.SkipLine(h(".shared")); got != wantLine {
		t.Errorf("modify_ link skip line:\n got %q\nwant %q", got, wantLine)
	}
	if got := p.SkipLine(h(".mine")); got != SkipMessage(h(".mine")) {
		t.Errorf("plain skip line = %q", got)
	}
	wantSkip := Skip{
		Text: "~/.shared is a link to ~/Sync/shared, outside the dotfiles, so dots leaves it alone",
		Fix:  "dots apply --force ~/.shared (replaces the link with a file)",
	}
	if got := p.SkipFor(h(".shared")); got != wantSkip {
		t.Errorf("modify_ link skip:\n got %+v\nwant %+v", got, wantSkip)
	}
	wantSkip = Skip{
		Text: "~/.mine is already there and isn't from dots, so dots leaves it alone",
		Fix:  "dots apply --force ~/.mine (replaces it; move it aside first to keep a copy)",
	}
	if got := p.SkipFor(h(".mine")); got != wantSkip {
		t.Errorf("plain skip:\n got %+v\nwant %+v", got, wantSkip)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestSkipMessage(t *testing.T) {
	home := fakeHome(t)
	got := SkipMessage(filepath.Join(home, ".zshrc"))
	want := "skip: ~/.zshrc exists and isn't managed by dots; move it aside or run dots apply --force ~/.zshrc"
	if got != want {
		t.Errorf("got %q", got)
	}
}

func TestCorp(t *testing.T) {
	home := fakeHome(t)
	clone := filepath.Join(home, "dotfiles")
	src := filepath.Join(clone, "home")
	write(t, filepath.Join(src, "dot_zshrc"), "z")
	write(t, filepath.Join(src, "dot_config/zsh/10-a.zsh"), "a")
	write(t, filepath.Join(src, "dot_config/zsh/20-b.zsh"), "b")
	write(t, filepath.Join(src, "dot_config/zsh/executable_c.zsh"), "c") // not plain: not linked
	write(t, filepath.Join(src, "dot_config/zsh/d.zsh.tmpl"), "d")       // template: not linked
	write(t, filepath.Join(src, "dot_config/git/config"), "g")
	write(t, filepath.Join(home, ".config/git/config"), "corp's own")
	must(t, os.MkdirAll(filepath.Join(home, ".config/zsh"), 0o755))
	must(t, os.Symlink(filepath.Join(src, "dot_config/zsh/gone.zsh"), filepath.Join(home, ".config/zsh/gone.zsh")))
	cfg := config.Defaults("acme")
	cfg.Profile = "corp"

	var out strings.Builder
	corp := func(dryRun bool, force map[string]bool) (string, Result) {
		t.Helper()
		out.Reset()
		res, err := Corp(cfg, dryRun, force, ui.New(&out))
		if err != nil {
			t.Fatalf("Corp: %v\n%s", err, out.String())
		}
		return out.String(), res
	}
	skipLine := "! ~/.config/git/config is already there and isn't from dots, so dots leaves it alone\n" +
		"              fix: dots apply --force ~/.config/git/config (moves it to ~/.config/git/config.before-dots first)\n"
	got, res := corp(true, nil)
	want := "  Files     · would link 3: ~/.zshrc, ~/.config/zsh/10-a.zsh, ~/.config/zsh/20-b.zsh\n" +
		"            · would remove 1 stale link: ~/.config/zsh/gone.zsh\n" +
		"            " + skipLine
	if got != want || res.ShellChanged {
		t.Errorf("dry run (shell changed %v):\n got:\n%s\nwant:\n%s", res.ShellChanged, got, want)
	}
	if _, err := os.Lstat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
		t.Fatal("dry run linked something")
	}

	got, res = corp(false, nil)
	if !strings.HasPrefix(got, "  Files     ✓ linked 3: ") || !strings.Contains(got, skipLine) || !res.ShellChanged {
		t.Errorf("apply (shell changed %v):\n%s", res.ShellChanged, got)
	}
	for _, p := range []string{".zshrc", ".config/zsh/10-a.zsh", ".config/zsh/20-b.zsh"} {
		if d, err := os.Readlink(filepath.Join(home, p)); err != nil || !strings.HasPrefix(d, src) {
			t.Errorf("%s: link %q, %v", p, d, err)
		}
	}
	for _, p := range []string{".config/zsh/executable_c.zsh", ".config/zsh/c.zsh", ".config/zsh/gone.zsh"} {
		if _, err := os.Lstat(filepath.Join(home, p)); !os.IsNotExist(err) {
			t.Errorf("%s exists", p)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".config/git/config")); string(b) != "corp's own" {
		t.Error("corp's git config was changed")
	}

	// Forcing moves the file aside, never deletes it.
	got, _ = corp(false, map[string]bool{filepath.Join(home, ".config/git/config"): true})
	if b, _ := os.ReadFile(filepath.Join(home, ".config/git/config.before-dots")); string(b) != "corp's own" {
		t.Error("forced file wasn't kept as .before-dots")
	}
	if !strings.Contains(got, "moved ~/.config/git/config to ~/.config/git/config.before-dots") {
		t.Errorf("forced:\n%s", got)
	}

	if got, res = corp(false, nil); got != "  Files     ✓ up to date\n" || res.ShellChanged {
		t.Errorf("second run:\n%s", got)
	}
}

// TestEnvSkipTools: DOTS_SKIP_TOOLS=1 reaches chezmoi's scripts only when set.
func TestEnvSkipTools(t *testing.T) {
	cfg := config.Config{PublicDir: "/p", PrivateDir: "/q", Profile: "full"}
	has := func() bool {
		for _, e := range Env(cfg, false) {
			if e == "DOTS_SKIP_TOOLS=1" {
				return true
			}
		}
		return false
	}
	t.Setenv("DOTS_SKIP_TOOLS", "")
	if has() {
		t.Error("DOTS_SKIP_TOOLS passed on while unset")
	}
	t.Setenv("DOTS_SKIP_TOOLS", "1")
	if !has() {
		t.Error("DOTS_SKIP_TOOLS=1 not passed on")
	}
}

// TestDecideDependents: while ~/.config/git/config is skipped as the user's
// own, the empty ~/.gitconfig isn't created; once it isn't skipped, it is.
func TestDecideDependents(t *testing.T) {
	home := fakeHome(t)
	repo := filepath.Join(filepath.Dir(home), "repo")
	src := filepath.Join(repo, "home")
	h := func(p string) string { return filepath.Join(home, p) }
	write(t, filepath.Join(src, "dot_config/git/config"), "[include]\n")
	write(t, filepath.Join(src, "create_empty_dot_gitconfig"), "")
	managed := map[string]Managed{
		h(".config/git/config"): {h(".config/git/config"), filepath.Join(src, "dot_config/git/config")},
		h(".gitconfig"):         {h(".gitconfig"), filepath.Join(src, "create_empty_dot_gitconfig")},
	}
	status := []StatusLine{{' ', 'M', h(".config/git/config")}, {' ', 'A', h(".gitconfig")}}
	plan := func() *Plan {
		p := &Plan{}
		decide(p, planInput{status: status, managed: managed, repos: fsx.NewRepos(repo), home: home})
		return p
	}

	write(t, h(".config/git/config"), "[user]\n\tname = me\n") // the user's own
	p := plan()
	if len(p.Steps) != 0 || !reflect.DeepEqual(p.Skips, []string{h(".config/git/config"), h(".gitconfig")}) {
		t.Fatalf("steps %v, skips %v; want both skipped", p.Targets(), p.Skips)
	}
	want := "skip: ~/.gitconfig isn't written while ~/.config/git/config is skipped: it would split git config --global writes away from the existing ~/.config/git/config"
	if got := p.SkipLine(h(".gitconfig")); got != want {
		t.Errorf("skip line:\n got %q\nwant %q", got, want)
	}
	wantSkip := Skip{Text: "~/.gitconfig waits for ~/.config/git/config: it would split git config --global writes away from the existing ~/.config/git/config"}
	if got := p.SkipFor(h(".gitconfig")); got != wantSkip {
		t.Errorf("skip:\n got %+v\nwant %+v", got, wantSkip)
	}
	if got := p.SkipFor(h(".config/git/config")).Fix; got != "dots adopt ~/.config/git/config (keeps its settings)" {
		t.Errorf("adopt fix = %q", got)
	}
	if p.Blocked[h(".gitconfig")] != h(".config/git/config") {
		t.Errorf("Blocked = %v", p.Blocked)
	}

	// Hidden in a skipped folder counts too.
	must(t, os.RemoveAll(h(".config/git")))
	write(t, h(".config/git"), "a file where the source has a folder")
	status = []StatusLine{{' ', 'M', h(".config/git")}, {' ', 'A', h(".config/git/config")}, {' ', 'A', h(".gitconfig")}}
	managed[h(".config/git")] = Managed{h(".config/git"), filepath.Join(src, "dot_config/git")}
	if p := plan(); len(p.Steps) != 0 {
		t.Errorf("hidden: steps %v; want none", p.Targets())
	}

	// Nothing there: both are applied.
	must(t, os.Remove(h(".config/git")))
	status = []StatusLine{{' ', 'A', h(".config/git/config")}, {' ', 'A', h(".gitconfig")}}
	if p := plan(); len(p.Skips) != 0 || len(p.Steps) != 2 {
		t.Errorf("fresh: steps %v, skips %v; want both applied", p.Targets(), p.Skips)
	}
}
