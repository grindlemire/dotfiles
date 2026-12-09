package check

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
)

// isolate gives git a clean config (no global hooks, signing or prefixes)
// and limits PATH to git plus the named extra tools, so results don't depend
// on what this machine has installed.
func isolate(t *testing.T, tools ...string) {
	t.Helper()
	bin := t.TempDir()
	for _, tool := range append([]string{"git"}, tools...) {
		p, err := exec.LookPath(tool)
		if err != nil {
			t.Skipf("%s not on PATH", tool)
		}
		if err := os.Symlink(p, filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := resolve(t.TempDir())
	gitT(t, dir, "init", "-q", "-b", "main")
	return dir
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	gitT(t, dir, "add", "-A")
	gitT(t, dir, "commit", "-q", "-m", msg)
}

// fixture makes a public and a private repo. The private one has a denylist
// and a few home/ files.
func fixture(t *testing.T) (pub, priv string, cfg config.Config) {
	t.Helper()
	pub, priv = newRepo(t), newRepo(t)
	write(t, priv, "denylist", "# private terms\nacme\nbox1\\.example\\.com\n")
	write(t, priv, "home/dot_config/git/private.gitconfig", "[user]\n")
	write(t, priv, "home/dot_claude/modify_settings.json", "#!/bin/sh\ncat\n")
	write(t, priv, "home/dot_gitconfig", "x\n")
	commitAll(t, priv, "private")

	write(t, pub, "README.md", "line one\nmentions acme already\nline three\n")
	write(t, pub, "home/dot_config/git/config", "[core]\n")
	commitAll(t, pub, "public")
	return pub, priv, config.Config{PublicDir: pub, PrivateDir: priv, Profile: "full"}
}

func runCheck(t *testing.T, o Options) (bool, string) {
	t.Helper()
	var buf bytes.Buffer
	o.Out = &buf
	ok, err := Run(o)
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, buf.String())
	}
	return ok, buf.String()
}

func wantLines(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func dontWant(t *testing.T, out string, bad ...string) {
	t.Helper()
	for _, b := range bad {
		if strings.Contains(out, b) {
			t.Errorf("output has %q:\n%s", b, out)
		}
	}
}

func TestStaged(t *testing.T) {
	isolate(t)
	pub, priv, cfg := fixture(t)

	// clean change first
	write(t, pub, "home/dot_config/zsh/10-aliases.zsh", "alias ll='ls -l'\n")
	gitT(t, pub, "add", "-A")
	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub})
	if !ok {
		t.Fatalf("clean change failed:\n%s", out)
	}
	wantLines(t, out, "summary: leak check ok; secret scan (built-in patterns) ok; placement ok")

	// now everything wrong at once
	write(t, pub, "README.md", "line one\nmentions acme already\nnew: ssh box1.example.com\nline three\n")
	write(t, pub, "home/dot_config/acme.conf", "nothing\n")
	write(t, pub, "home/dot_config/tok", "a\nb\nexport GH="+fake("ghp_", rnd, "abcd")+"\n")
	write(t, pub, "home/dot_config/ok", "export GH="+fake("ghp_", rnd, "abcd")+" # "+AllowSecretMarker+"\n")
	write(t, pub, "random/file.txt", "x\n")
	write(t, pub, "home/.zshrc", "x\n")
	write(t, pub, "home/dot_gitconfig", "x\n")                           // the private repo has it
	write(t, pub, "home/dot_claude/modify_settings.json", "#!/bin/sh\n") // modify_ in both: allowed
	write(t, pub, "home/dot_config/git/ignore", ".DS_Store\n")           // shared parent dir: allowed
	write(t, pub, "home/dot_config/bad.tmpl", "{{ if }}\n")
	gitT(t, pub, "add", "-A")
	write(t, pub, "home/dot_config/unstaged", "acme\n") // not staged: not checked

	ok, out = runCheck(t, Options{Config: cfg, Repo: "public", Root: pub})
	if ok {
		t.Fatalf("expected failure:\n%s", out)
	}
	wantLines(t, out,
		"README.md:3: /box1\\.example\\.com/ (denylist line 3): new: ssh box1.example.com",
		"home/dot_config/acme.conf (path): /acme/",
		"home/dot_config/tok:3: GitHub token: ghp_",
		"random/file.txt: not an allowed place",
		"home/.zshrc: .zshrc: chezmoi ignores names",
		"home/dot_gitconfig: ~/.gitconfig is also managed by the private repo (home/dot_gitconfig)",
		"home/dot_config/bad.tmpl: template doesn't parse",
		"only parsed with text/template (chezmoi isn't on PATH)",
		"leak check FAILED (2)",
		"secret scan (built-in patterns) FAILED (1)",
	)
	dontWant(t, out, "README.md:2", "unstaged", "modify_settings", "home/dot_config/ok", "git/ignore", rnd)

	// the private repo: no leak check, same placement rules
	write(t, priv, "home/dot_config/zsh/10-aliases.zsh", "x\n") // the public index has it
	write(t, priv, "dot.toml", "[relay]\naddr = \"x:1\"\n\n[check]\nallow = [\n  \"legacy-dir/\", # old\n  'old.sh',\n]\n")
	write(t, priv, "legacy-dir/a", "x\n")
	write(t, priv, "old.sh", "x\n")
	write(t, priv, "notallowed.txt", "acme\n")
	gitT(t, priv, "add", "-A")
	ok, out = runCheck(t, Options{Config: cfg, Repo: "private", Root: priv})
	if ok {
		t.Fatalf("expected failure:\n%s", out)
	}
	wantLines(t, out,
		"leak check skipped (private repo)",
		"notallowed.txt: not an allowed place",
		"home/dot_config/zsh/10-aliases.zsh: ~/.config/zsh/10-aliases.zsh is also managed by the public repo",
	)
	dontWant(t, out, "legacy-dir", "old.sh", "dot.toml:")
}

func TestStagedRenameAndLineNumbers(t *testing.T) {
	isolate(t)
	pub, _, cfg := fixture(t)
	write(t, pub, "docs/notes.md", strings.Repeat("filler\n", 20))
	commitAll(t, pub, "notes")
	gitT(t, pub, "mv", "docs/notes.md", "docs/acme-notes.md")
	lines := strings.Repeat("filler\n", 10) + "box1.example.com\n" + strings.Repeat("filler\n", 10)
	write(t, pub, "docs/acme-notes.md", lines)
	gitT(t, pub, "add", "-A")
	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub})
	if ok {
		t.Fatalf("expected failure:\n%s", out)
	}
	wantLines(t, out, "docs/acme-notes.md (path): /acme/", "docs/acme-notes.md:11: /box1")
}

func TestRange(t *testing.T) {
	isolate(t)
	pub, _, cfg := fixture(t)
	base := strings.TrimSpace(gitT(t, pub, "rev-parse", "HEAD"))
	write(t, pub, "home/dot_config/x.conf", "one\ntwo acme\n")
	write(t, pub, "home/dot_config/t.tmpl", "{{ if .x }}\n") // broken in the range
	commitAll(t, pub, "add x")
	write(t, pub, "home/dot_config/t.tmpl", "fixed in the working tree, not in the range\n")
	write(t, pub, "home/dot_config/later", "acme\n")
	gitT(t, pub, "add", "-A") // staged but outside the range

	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub, Mode: "range", Range: base + "..HEAD"})
	if ok {
		t.Fatalf("expected failure:\n%s", out)
	}
	wantLines(t, out, "home/dot_config/x.conf:2: /acme/", "home/dot_config/t.tmpl: template doesn't parse")
	dontWant(t, out, "later")

	ok, out = runCheck(t, Options{Config: cfg, Repo: "public", Root: pub, Mode: "range", Range: "HEAD..HEAD"})
	if !ok {
		t.Fatalf("empty range failed:\n%s", out)
	}
}

func TestMissingDenylistAndOtherRepo(t *testing.T) {
	isolate(t)
	pub := newRepo(t)
	write(t, pub, "home/dot_x", "acme\n")
	gitT(t, pub, "add", "-A")
	cfg := config.Config{PublicDir: pub, PrivateDir: filepath.Join(t.TempDir(), "nope")}
	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub})
	if !ok {
		t.Fatalf("should pass:\n%s", out)
	}
	wantLines(t, out, "leak check skipped (no denylist at", "overlap check skipped: the private repo isn't cloned")
}

func TestAllAndFilesModes(t *testing.T) {
	isolate(t)
	pub, _, cfg := fixture(t)
	write(t, pub, "home/dot_new", "fine\n")
	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub, Mode: "all"})
	if ok {
		t.Fatalf("README.md mentions a term; --all should fail:\n%s", out)
	}
	wantLines(t, out, "README.md:2: /acme/")
	ok, out = runCheck(t, Options{Config: cfg, Repo: "public", Root: pub, Mode: "files", Files: []string{"home/dot_new"}})
	if !ok {
		t.Fatalf("files mode failed:\n%s", out)
	}
}

func TestTemplatesWithChezmoi(t *testing.T) {
	isolate(t, "chezmoi")
	pub, _, cfg := fixture(t)
	write(t, pub, "home/.chezmoi.toml.tmpl", `{{- $gui := promptBoolOnce . "gui" "GUI" -}}
{{- $profile := promptStringOnce . "profile" "profile" -}}
mode = "symlink"
[data]
gui = {{ $gui }}
profile = {{ $profile | quote }}
`)
	write(t, pub, "home/dot_config/good.tmpl", `{{ if eq .profile "full" }}full{{ end }} {{ .gui }} {{ .chezmoi.os }}`)
	write(t, pub, "home/dot_config/bad.tmpl", `{{ .missing.key }}`)
	write(t, pub, "home/dot_config/secretish.tmpl", `{{ onepasswordRead "op://v/i/f" }}`)
	write(t, pub, "home/.chezmoitemplates/part", `{{ .x }}`)
	gitT(t, pub, "add", "-A")
	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub})
	if ok {
		t.Fatalf("expected failure:\n%s", out)
	}
	wantLines(t, out,
		"home/dot_config/bad.tmpl: template doesn't render",
		"rendered with chezmoi execute-template",
		"calls onepasswordRead",
	)
	dontWant(t, out, "good.tmpl", ".chezmoi.toml.tmpl:", "secretish.tmpl:", "chezmoitemplates/part:")
}

func TestDetectRepo(t *testing.T) {
	isolate(t)
	pub, priv := newRepo(t), newRepo(t)
	link := filepath.Join(t.TempDir(), "dotfiles")
	if err := os.Symlink(pub, link); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{PublicDir: link, PrivateDir: priv}
	write(t, pub, "a/b", "x")
	for dir, want := range map[string]string{filepath.Join(pub, "a"): "public", priv: "private"} {
		name, root, err := DetectRepo(cfg, dir, "")
		if err != nil || name != want {
			t.Errorf("DetectRepo(%s) = %q, %v; want %q", dir, name, err, want)
		}
		if root == "" {
			t.Errorf("DetectRepo(%s): empty root", dir)
		}
	}
	// a worktree of the public repo counts as public
	write(t, pub, "f", "x")
	commitAll(t, pub, "init")
	wt := filepath.Join(resolve(t.TempDir()), "wt")
	gitT(t, pub, "worktree", "add", "-q", wt)
	if name, root, err := DetectRepo(cfg, wt, ""); err != nil || name != "public" || root != wt {
		t.Errorf("worktree: %q %q %v", name, root, err)
	}
	other := newRepo(t)
	if _, _, err := DetectRepo(cfg, other, ""); err == nil || !strings.Contains(err.Error(), "--repo") {
		t.Errorf("unrelated repo: err = %v", err)
	}
	if name, root, err := DetectRepo(cfg, other, "private"); err != nil || name != "private" || root != other {
		t.Errorf("--repo private: %q %q %v", name, root, err)
	}
}

func TestOverlap(t *testing.T) {
	tr := func(srcs ...string) []Entry {
		var es []Entry
		for _, s := range srcs {
			es = append(es, Translate(s, false))
		}
		return es
	}
	this := tr("dot_config/git/config", "private_dot_ssh/config", "dot_claude/modify_settings.json",
		"dot_foo", "dot_dir/file", "exact_dot_vim/vimrc", "run_once_x.sh", "dot_bar/inner")
	other := tr("dot_config/git/private.gitconfig", "private_dot_ssh/config.d/x.conf", "dot_claude/modify_settings.json",
		"private_dot_foo", "dot_dir", "dot_vim/plugin.vim", "run_once_x.sh", "exact_dot_bar/other")
	probs := overlapCheck(this, other, "private", nil)
	var got []string
	for _, p := range probs {
		got = append(got, p.File+": "+p.Msg)
	}
	joined := strings.Join(got, "\n")
	for _, w := range []string{
		"home/dot_foo: ~/.foo is also managed by the private repo (home/private_dot_foo)",
		"home/dot_dir/file: ~/.dir is a file in the private repo",
		"home/exact_dot_vim/vimrc: ~/.vim is an exact_ directory here: applying it would delete ~/.vim/plugin.vim",
		"home/dot_bar/inner: ~/.bar is an exact_ directory in the private repo",
	} {
		if !strings.Contains(joined, w) {
			t.Errorf("missing %q in:\n%s", w, joined)
		}
	}
	for _, b := range []string{"git/config", "ssh/config", "modify_settings", "run_once"} {
		if strings.Contains(joined, b) {
			t.Errorf("unexpected %q in:\n%s", b, joined)
		}
	}
	if len(probs) != 4 {
		t.Errorf("got %d problems, want 4:\n%s", len(probs), joined)
	}
	// restricted to changed sources
	if p := overlapCheck(this, other, "private", map[string]bool{"dot_config/git/config": true}); len(p) != 0 {
		t.Errorf("restricted: %v", p)
	}
}

func TestParseCheckAllow(t *testing.T) {
	got, err := parseCheckAllow([]byte(`
[relay]
allow = ["not this"]
[check]
# comment
allow = ["a/", 'b.sh', "c # not a comment"] # trailing
[other]
allow = ["nor this"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "|") != "a/|b.sh|c # not a comment" {
		t.Errorf("got %q", got)
	}
	if _, err := parseCheckAllow([]byte("[check]\nallow = \"x\"\n")); err == nil {
		t.Error("want error for a non-array")
	}
}

func TestAllowedPath(t *testing.T) {
	for p, want := range map[string]bool{
		"dot/go.mod": true, "home/dot_x": true, "README.md": true, "mise/config.toml": false, "zshrc.sh": false,
		"mise/other.toml": false, ".DS_Store": false, "dotx": false, "skills/a/SKILL.md": true,
		"claude/statusline.sh": true, "claude/other": false,
	} {
		if got := allowedPath(p, publicAllowed); got != want {
			t.Errorf("allowedPath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestDelims(t *testing.T) {
	l, r := delims("# chezmoi:template:left-delimiter=\"[[\" right-delimiter=]]\n[[ .x ]]")
	if l != "[[" || r != "]]" {
		t.Errorf("delims = %q %q", l, r)
	}
	if err := parseTemplate("x", "# chezmoi:template:left-delimiter=[[ right-delimiter=]]\n{{ not a template [[ .x ]]"); err != nil {
		t.Errorf("custom delimiters: %v", err)
	}
	if err := parseTemplate("x", `{{ joinPath .chezmoi.homeDir ".config" | quote }}{{ includeTemplate "x" . }}{{ toToml (dict "a" 1) }}`); err != nil {
		t.Errorf("chezmoi funcs: %v", err)
	}
	if err := parseTemplate("x", `{{ nosuchfunc }}`); err == nil {
		t.Error("unknown function parsed")
	}
}

func TestMainUsage(t *testing.T) {
	if code := Main([]string{"--staged", "--all"}); code != 2 {
		t.Errorf("--staged --all: exit %d, want 2", code)
	}
	if code := Main([]string{"--repo", "nope"}); code != 2 {
		t.Errorf("--repo nope: exit %d, want 2", code)
	}
	if code := Main([]string{"extra"}); code != 2 {
		t.Errorf("extra arg: exit %d, want 2", code)
	}
}

// TestGitleaksIntegration uses a stand-in gitleaks that reports two
// findings, one on a line with the allow marker, and checks the report is
// read, filtered and printed.
func TestGitleaksIntegration(t *testing.T) {
	isolate(t)
	pub, _, cfg := fixture(t)
	bin := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))[0]
	script := `#!/bin/sh
# record the subcommand, then write a JSON report where --report-path says
printf '%s\n' "$1" > "${0%/*}/gitleaks-args"
while [ $# -gt 0 ]; do
  if [ "$1" = "--report-path" ]; then out="$2"; fi
  shift
done
printf '[{"RuleID":"generic-api-key","Description":"Generic API Key","File":"home/dot_a","StartLine":2,"Match":"REDACTED"},{"RuleID":"x","Description":"X","File":"home/dot_a","StartLine":3,"Match":"REDACTED"}]' > "$out"
`
	if err := os.WriteFile(filepath.Join(bin, "gitleaks"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, pub, "home/dot_a", "one\ntwo\nthree "+AllowSecretMarker+"\n")
	gitT(t, pub, "add", "-A")
	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub})
	if ok {
		t.Fatalf("expected failure:\n%s", out)
	}
	wantLines(t, out, "home/dot_a:2: gitleaks: Generic API Key: REDACTED", "secret scan (gitleaks) FAILED (1)")
	dontWant(t, out, "home/dot_a:3")
	args, _ := os.ReadFile(filepath.Join(bin, "gitleaks-args"))
	if strings.TrimSpace(string(args)) != "git" {
		t.Errorf("gitleaks subcommand = %q, want git", args)
	}
}
