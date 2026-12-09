package doctor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// section runs check in a Git section and returns what it prints, every
// check when verbose.
func section(verbose bool, check func(s *ui.Section)) string {
	var b strings.Builder
	p := ui.New(&b)
	p.Verbose = verbose
	s := p.Section("Git", "all good")
	check(s)
	s.Done()
	return b.String()
}

func TestMiseProblems(t *testing.T) {
	out := `version: 2026.12.4

env_vars:
  (none)

2 problems found:

1. mise is not activated, run mise help activate or
   read documentation for activation instructions.

2. failed to load settings: No such file or directory (os error 2)

1 warning found:

1. something minor
`
	want := []string{
		"mise is not activated, run mise help activate or read documentation for activation instructions.",
		"failed to load settings: No such file or directory (os error 2)",
	}
	if got := miseProblems(out); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	if text, fix := misePlain(want[0]); text != "mise isn't active in this shell" || !strings.HasPrefix(fix, "open a new terminal") {
		t.Errorf("not activated: %q, fix %q", text, fix)
	}
	if text, fix := misePlain(want[1]); text != "mise: failed to load settings: No such file or directory (os error 2)" || fix != "mise doctor" {
		t.Errorf("other problem: %q, fix %q", text, fix)
	}
}

func TestCorpRepoChecks(t *testing.T) {
	runtest.FakeHome(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	cfg := config.Defaults("acme")
	cfg.Profile = "corp"
	for _, verbose := range []bool{false, true} {
		var out strings.Builder
		p := ui.New(&out)
		p.Verbose = verbose
		Run(cfg, true, p)
		if _, fails := p.Problems(); fails != 1 || !strings.Contains(out.String(), "✗ dotfiles isn't cloned at ~/dotfiles\n              fix: dots init\n") {
			t.Errorf("want one fail for the missing public clone:\n%s", out.String())
		}
		for _, full := range []string{"chezmoi", "ssh agent", "Secrets", "Tools"} {
			if strings.Contains(out.String(), full) {
				t.Errorf("corp doctor checked full-profile things (%s):\n%s", full, out.String())
			}
		}
	}
}

// TestQuietGroups: a group with no problem is its one all-good line; one
// with a problem shows only the problem and its fix.
func TestQuietGroups(t *testing.T) {
	home := runtest.FakeHome(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	cfg := config.Defaults("acme")
	cfg.Profile = "corp"
	runtest.Must(t, os.MkdirAll(filepath.Join(home, ".config"), 0o755))
	runtest.Must(t, os.Symlink(filepath.Join(cfg.PublicDir, "gone"), filepath.Join(home, ".config", "gone")))
	var out strings.Builder
	p := ui.New(&out)
	Run(cfg, false, p)
	got := out.String()
	for _, want := range []string{
		"  Setup     ! there's no dots config yet, so dots uses the defaults\n              fix: dots init\n",
		"! 1 link points to files the repos no longer have: ~/.config/gone\n              fix: rm ~/.config/gone\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "✓") {
		t.Errorf("quiet output shows ok checks in a group with problems:\n%s", got)
	}
}

// TestGhostscriptIsNotGitStack: a gs on PATH that is Ghostscript is reported
// as such, not as GitStack's gs.
func TestGhostscriptIsNotGitStack(t *testing.T) {
	home := runtest.FakeHome(t)
	gs := filepath.Join(home, "bin", "gs")
	runtest.Write(t, gs, "#!/bin/sh\necho 10.08.0\n")
	runtest.Must(t, os.Chmod(gs, 0o755))
	t.Setenv("PATH", filepath.Dir(gs)+":/usr/bin:/bin")
	got := section(false, func(s *ui.Section) { checkTools(s, true) })
	if !strings.Contains(got, "the gs on PATH (~/bin/gs) is Ghostscript, not GitStack\n              fix: mise install\n") {
		t.Errorf("Ghostscript not called out:\n%s", got)
	}
}

// TestSigningFollowsGit: the signing settings come from where git reads
// them, includes too. An empty ~/.gitconfig next to the XDG config made
// git config --global read only ~/.gitconfig, so doctor said no key was set.
func TestSigningFollowsGit(t *testing.T) {
	home := runtest.FakeHome(t)
	runtest.Write(t, filepath.Join(home, ".config/git/config"), "[include]\n\tpath = ~/.config/git/identity\n")
	runtest.Write(t, filepath.Join(home, ".config/git/identity"), "[user]\n\tsigningkey = ssh-ed25519 AAAA\n[commit]\n\tgpgsign = true\n[gpg]\n\tformat = ssh\n")
	runtest.Write(t, filepath.Join(home, ".gitconfig"), "")
	if got := section(true, checkSigning); got != "  Git       ✓ commits signed with ssh\n" {
		t.Errorf("got %q", got)
	}
}

// TestGitconfigOverrides: keys in ~/.gitconfig that the managed config (with
// its includes) also sets, and includes there, are reported; a tool's own
// keys are not.
func TestGitconfigOverrides(t *testing.T) {
	home := runtest.FakeHome(t)
	runtest.Write(t, filepath.Join(home, ".config/git/config"), "[pull]\n\trebase = false\n[include]\n\tpath = ~/.config/git/identity\n")
	runtest.Write(t, filepath.Join(home, ".config/git/identity"), "[user]\n\temail = me@example.com\n")
	check := func(gitconfig string) string {
		t.Helper()
		runtest.Write(t, filepath.Join(home, ".gitconfig"), gitconfig)
		return section(true, checkGitconfigOverrides)
	}
	if got := check(""); got != "  Git       ✓ ~/.gitconfig overrides nothing dots sets\n" {
		t.Errorf("empty: %q", got)
	}
	if got := check("[credential \"https://github.com\"]\n\thelper = gh\n"); !strings.Contains(got, "✓") {
		t.Errorf("a tool's key: %q", got)
	}
	got := check("[user]\n\temail = old@example.com\n[pull]\n\trebase = true\n[include]\n\tpath = ~/old.gitconfig\n")
	if !strings.Contains(got, "! ~/.gitconfig sets user.email, pull.rebase, include.path, and git reads it last") ||
		!strings.Contains(got, "fix: move what you want to keep to ~/.config/git/local.gitconfig") {
		t.Errorf("overrides: %q", got)
	}
}

// TestLeftoverLinks: a link into a clone that no source manages is a
// leftover; managed links, links elsewhere, links deeper than the walk and
// anything inside a clone are not reported.
func TestLeftoverLinks(t *testing.T) {
	home := runtest.FakeHome(t)
	h := func(p string) string { return filepath.Join(home, p) }
	clone := h("dotfiles")
	runtest.Write(t, filepath.Join(clone, "mise/config.toml"), "[tools]\n")
	runtest.Write(t, filepath.Join(clone, "home/dot_zshrc"), "\n")
	link := func(target, dest string) {
		t.Helper()
		runtest.Must(t, os.MkdirAll(filepath.Dir(h(target)), 0o755))
		runtest.Must(t, os.Symlink(dest, h(target)))
	}
	link(".config/mise/config.toml", filepath.Join(clone, "mise/config.toml")) // leftover
	link(".zshrc", filepath.Join(clone, "home/dot_zshrc"))                     // managed
	link(".config/other", "/somewhere/else")                                   // not into a repo
	link(".config/a/b/deep", filepath.Join(clone, "mise/config.toml"))         // deeper than the walk
	link("dotfiles/inner", filepath.Join(clone, "mise"))                       // inside the clone
	link(".ssh/old", "../dotfiles/mise/config.toml")                           // relative, leftover

	repos := fsx.NewRepos(clone, h("dotfiles-private"))
	got := leftoverLinks(home, repos, map[string]bool{h(".zshrc"): true})
	want := [][2]string{
		{h(".config/mise/config.toml"), filepath.Join(clone, "mise/config.toml")},
		{h(".ssh/old"), filepath.Join(clone, "mise/config.toml")},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// A clone configured at ~/dotfiles that links to where the repo really lives
// is the clone, not a leftover.
func TestLeftoverLinksSkipsCloneLinks(t *testing.T) {
	home := runtest.FakeHome(t)
	h := func(p string) string { return filepath.Join(home, p) }
	real := h("code/personal/dotfiles")
	runtest.Write(t, filepath.Join(real, "home/dot_zshrc"), "\n")
	runtest.Must(t, os.Symlink(real, h("dotfiles")))

	repos := fsx.NewRepos(h("dotfiles"), h("dotfiles-private"))
	if got := leftoverLinks(home, repos, map[string]bool{}); len(got) != 0 {
		t.Errorf("got %q, want no leftovers", got)
	}
}

func TestDotsCopies(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	for _, d := range []string{a, b} {
		runtest.Write(t, filepath.Join(d, "dots"), "#!/bin/sh\n")
		runtest.Must(t, os.Chmod(filepath.Join(d, "dots"), 0o755))
	}
	// the same folder twice counts once
	got := dotsCopies(strings.Join([]string{a, b, a, filepath.Join(a, "missing")}, string(os.PathListSeparator)))
	want := []string{filepath.Join(a, "dots"), filepath.Join(b, "dots")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := dotsCopies(a); len(got) != 1 {
		t.Errorf("one copy: %q", got)
	}
}

// TestDotsCopiesFix: the fix removes every copy but the one go install
// makes, or, without one, every copy but the first.
func TestDotsCopiesFix(t *testing.T) {
	home := runtest.FakeHome(t)
	gobin, other := filepath.Join(home, "go", "bin"), filepath.Join(home, "my bin")
	for _, d := range []string{gobin, other} {
		runtest.Write(t, filepath.Join(d, "dots"), "#!/bin/sh\n")
		runtest.Must(t, os.Chmod(filepath.Join(d, "dots"), 0o755))
	}
	t.Setenv("PATH", other+":"+gobin)
	got := section(false, checkDotsCopies)
	if !strings.Contains(got, "! dots is on PATH 2 times, and the first one runs: ~/my bin/dots, ~/go/bin/dots\n") ||
		!strings.Contains(got, "fix: rm ~/'my bin/dots'\n") {
		t.Errorf("got:\n%s", got)
	}
}

func TestAgo(t *testing.T) {
	for d, want := range map[time.Duration]string{
		20 * time.Second:         "just now",
		time.Minute:              "1 minute ago",
		13 * time.Minute:         "13 minutes ago",
		5 * time.Hour:            "5 hours ago",
		9 * 24 * time.Hour:       "9 days ago",
		47*time.Hour + time.Hour: "2 days ago",
	} {
		if got := ago(d); got != want {
			t.Errorf("ago(%v) = %q, want %q", d, got, want)
		}
	}
}

// TestIdentities: each per-org identity is checked in a repo where its
// includeIf holds. A [user] in ~/.gitconfig, which git reads after
// everything in ~/.config/git/config, wins over the org's email: the bug
// this check is for.
func TestIdentities(t *testing.T) {
	home := runtest.FakeHome(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	h := func(p string) string { return filepath.Join(home, p) }
	runtest.Write(t, h(".config/git/config"), "[include]\n\tpath = ~/.config/git/identity\n[include]\n\tpath = ~/.config/git/orgs.gitconfig\n")
	runtest.Write(t, h(".config/git/identity"), "[user]\n\temail = me@example.com\n")
	runtest.Write(t, h(".config/git/orgs.gitconfig"), `[includeIf "gitdir:~/code/acme/"]
	path = ~/.config/git/acme.gitconfig
[includeIf "hasconfig:remote.*.url:git@github.com:acme/**"]
	path = ~/.config/git/acme.gitconfig
[includeIf "gitdir:~/code/gone/"]
	path = ~/.config/git/acme.gitconfig
[include]
	path = ~/.config/git/allowed_signers.gitconfig
`)
	runtest.Write(t, h(".config/git/acme.gitconfig"), "[user]\n\temail = me@acme.example\n[include]\n\tpath = ~/.config/git/acme.key.gitconfig\n")
	runtest.Write(t, h(".config/git/acme.key.gitconfig"), "[user]\n\tsigningkey = ~/.ssh/acme.pub\n[core]\n\tsshCommand = ssh -i ~/.ssh/acme -o IdentitiesOnly=yes\n")
	runtest.Write(t, h(".ssh/acme.pub"), "ssh-ed25519 AAAAacme me@acme.example\n")
	runtest.Must(t, os.MkdirAll(h("code/acme"), 0o755))

	ghCalls := 0
	ghKeys := []string{"ssh-ed25519 AAAAacme other-comment"}
	old := githubSigningKeys
	githubSigningKeys = func() ([]string, bool) { ghCalls++; return ghKeys, true }
	t.Cleanup(func() { githubSigningKeys = old })

	check := func(verbose bool) string {
		t.Helper()
		ghCalls = 0
		o := readOrgs()
		if names := o.names(); !reflect.DeepEqual(names, []string{"acme"}) {
			t.Errorf("names %q", names)
		}
		got := section(verbose, func(s *ui.Section) { checkIdentities(s, o) })
		if ghCalls > 1 {
			t.Errorf("gh asked %d times in one run", ghCalls)
		}
		return got
	}

	want := "  Git       ✓ acme: me@acme.example in ~/code/acme/\n" +
		"            ✓ acme: me@acme.example for remotes git@github.com:acme/**\n" +
		"            · acme in ~/code/gone/: skipped, the folder isn't on this machine\n"
	if got := check(true); got != want {
		t.Errorf("clean:\n%s\nwant:\n%s", got, want)
	}
	if got := check(false); got != "  Git       ✓ all good\n" {
		t.Errorf("clean, quiet: %q", got)
	}

	ghKeys = nil
	if got := check(false); got != "  Git       ! the acme identity: its signing key isn't on GitHub, so its commits show as unverified\n"+
		"              fix: gh ssh-key add ~/.ssh/acme.pub --type signing\n" {
		t.Errorf("unregistered key:\n%s", got)
	}
	ghKeys = []string{"ssh-ed25519 AAAAacme"}

	// both conditions lose to ~/.gitconfig: one line says so
	runtest.Write(t, h(".gitconfig"), "[user]\n\temail = me@example.com\n")
	got := check(false)
	if n := strings.Count(got, "!"); n != 1 {
		t.Errorf("want one problem line for both conditions, got %d:\n%s", n, got)
	}
	if !strings.Contains(got, "! the acme identity: commits use me@example.com, not me@acme.example\n") ||
		!strings.Contains(got, "fix: git config --show-origin --get-all user.email") {
		t.Errorf("override not explained:\n%s", got)
	}
	runtest.Must(t, os.Remove(h(".gitconfig")))

	// only the gitdir condition loses: the line names it
	runtest.Write(t, h(".config/git/config"), "[include]\n\tpath = ~/.config/git/identity\n[include]\n\tpath = ~/.config/git/orgs.gitconfig\n"+
		"[includeIf \"gitdir:~/code/acme/\"]\n\tpath = ~/.config/git/late.gitconfig\n")
	runtest.Write(t, h(".config/git/late.gitconfig"), "[user]\n\temail = late@example.com\n")
	got = check(true)
	if !strings.Contains(got, "✓ acme: me@acme.example for remotes git@github.com:acme/**\n") ||
		!strings.Contains(got, "! the acme identity: commits use late@example.com, not me@acme.example (in ~/code/acme/)\n") {
		t.Errorf("one condition losing:\n%s", got)
	}

	if _, err := os.Stat(h("code/gone")); !os.IsNotExist(err) {
		t.Errorf("the missing folder was created (%v)", err)
	}
	for _, dir := range []string{h("code/acme"), tmp} {
		if left, _ := os.ReadDir(dir); len(left) > 0 {
			t.Errorf("left behind in %s: %v", dir, left)
		}
	}
}

// TestIdentitiesNone: no orgs.gitconfig, nothing to say; one without
// includeIf lines, one ok line.
func TestIdentitiesNone(t *testing.T) {
	home := runtest.FakeHome(t)
	check := func(s *ui.Section) { checkIdentities(s, readOrgs()) }
	if got := section(true, check); got != "" {
		t.Errorf("no orgs.gitconfig: %q", got)
	}
	runtest.Write(t, filepath.Join(home, ".config/git/orgs.gitconfig"), "[include]\n\tpath = ~/.config/git/allowed_signers.gitconfig\n")
	if got := section(true, check); got != "  Git       ✓ no per-org identities in ~/.config/git/orgs.gitconfig\n" {
		t.Errorf("no includeIf: %q", got)
	}
}

func TestMiseMissingIsOneLine(t *testing.T) {
	for spec, want := range map[string]string{
		"npm:cf@0.15.0": "cf", "aqua:jqlang/jq@latest": "jq", "node@22": "node", "npm:@upstash/cli@1": "cli",
	} {
		if got := toolName(spec); got != want {
			t.Errorf("toolName(%q) = %q, want %q", spec, got, want)
		}
	}
}
