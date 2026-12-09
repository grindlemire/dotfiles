package add

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/check"
	"github.com/grindlemire/dotfiles/dot/internal/config"
)

func TestParseArgs(t *testing.T) {
	o, err := parseArgs([]string{"~/.zshrc", "--private", "--dry-run"})
	if err != nil || o.Path != "~/.zshrc" || o.Where != "private" || !o.DryRun {
		t.Errorf("got %+v, %v", o, err)
	}
	for _, bad := range [][]string{{}, {"a", "b"}, {"--public", "--private", "a"}, {"--nope", "a"}} {
		if _, err := parseArgs(bad); err == nil {
			t.Errorf("parseArgs(%q): want error", bad)
		}
	}
}

func TestAreaAndSlug(t *testing.T) {
	for rel, want := range map[string][2]string{
		".zshrc":                      {"zshrc", "zshrc"},
		".config/ghostty/config":      {"ghostty", "config"},
		".config/starship.toml":       {"starship", "starship-toml"},
		".local/share/acme/x.json":    {"acme", "x-json"},
		".local/bin/tool":             {"tool", "tool"},
		"Library/Application Support": {"Library", "application-support"},
		".ssh/config":                 {"ssh", "config"},
	} {
		if a, s := area(rel), slug(rel); a != want[0] || s != want[1] {
			t.Errorf("area/slug(%q) = %q %q, want %q %q", rel, a, s, want[0], want[1])
		}
	}
}

func TestEscapeTerm(t *testing.T) {
	for _, term := range []string{"AcmeCorp", "box1.example.com", "a+b (c)", "#tag", "x|y", "10.0.0.1", "[z]"} {
		e := EscapeTerm(term)
		terms, err := check.ParseDenylist([]byte(e+"\n"), "denylist")
		if err != nil || len(terms) != 1 {
			t.Errorf("EscapeTerm(%q) = %q: %v (%d terms)", term, e, err, len(terms))
			continue
		}
		if !terms[0].Match("before " + strings.ToUpper(term) + " after") {
			t.Errorf("%q doesn't match its own term", term)
		}
		if term == "box1.example.com" && terms[0].Match("box1xexample.com") {
			t.Errorf("dot isn't escaped: %q", e)
		}
	}
}

func TestAppendTerms(t *testing.T) {
	list := filepath.Join(t.TempDir(), "denylist")
	if err := os.WriteFile(list, []byte("# terms\nacme"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := appendTerms(list, "~/.config/x", []string{"box1.example.com", "acme"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(list)
	want := "# terms\nacme\n\n# added with dots add ~/.config/x\nbox1\\.example\\.com\n"
	if string(got) != want {
		t.Errorf("denylist =\n%q\nwant\n%q", got, want)
	}
	// nothing new: file unchanged
	if err := appendTerms(list, "~/.y", []string{"acme"}); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(list); string(again) != want {
		t.Errorf("unchanged list was rewritten: %q", again)
	}
}

func TestShellJoin(t *testing.T) {
	got := shellJoin([]string{"gs", "commit", "-m", "zsh: manage ~/.zshrc", "it's"})
	want := `gs commit -m 'zsh: manage ~/.zshrc' 'it'\''s'`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// fakeWorld is a home folder and two repos, with a runner that plays
// chezmoi, runs real git, and records (never runs) gs.
type fakeWorld struct {
	home, pub, priv string
	cfg             config.Config
	cmds            []string // every command run, as shell lines
	managed         []string
	differ          bool // chezmoi add writes something else
	checkFails      bool // dots check reports a problem
	checked         []string
}

func newWorld(t *testing.T) *fakeWorld {
	t.Helper()
	root := t.TempDir()
	root, _ = filepath.EvalSymlinks(root)
	w := &fakeWorld{home: filepath.Join(root, "home"), pub: filepath.Join(root, "pub"), priv: filepath.Join(root, "priv")}
	for _, d := range []string{w.home, filepath.Join(w.pub, "home"), filepath.Join(w.priv, "home")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", w.home)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, d := range []string{w.pub, w.priv} {
		if out, err := exec.Command("git", "-C", d, "init", "-q", "-b", "main").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
	}
	w.cfg = config.Config{PublicDir: w.pub, PrivateDir: w.priv, Profile: "full"}
	return w
}

func (w *fakeWorld) run(dir, name string, args ...string) ([]byte, error) {
	w.cmds = append(w.cmds, shellJoin(append([]string{filepath.Base(name)}, args...)))
	switch filepath.Base(name) {
	case "gs":
		return []byte("(gs not run in tests)\n"), nil
	case "git":
		return runCmd(dir, "git", args...)
	case "chezmoi":
		src := ""
		for i, a := range args {
			if a == "--source" {
				src = args[i+1]
			}
		}
		verb, rest := "", []string(nil)
		for i, a := range args {
			if a == "managed" || a == "add" || a == "apply" || a == "source-path" {
				verb, rest = a, args[i+1:]
				break
			}
		}
		switch verb {
		case "managed":
			return []byte(strings.Join(w.managed, "\n")), nil
		case "add":
			data, err := os.ReadFile(rest[0])
			if err != nil {
				return nil, err
			}
			if w.differ {
				data = append(data, "changed\n"...)
			}
			dst := w.sourceFor(src, rest[0])
			os.MkdirAll(filepath.Dir(dst), 0o755)
			return nil, os.WriteFile(dst, data, 0o644)
		case "source-path":
			var out []string
			for _, p := range rest {
				out = append(out, w.sourceFor(src, p))
			}
			return []byte(strings.Join(out, "\n") + "\n"), nil
		case "apply":
			target := rest[len(rest)-1]
			if err := os.Remove(target); err != nil {
				return nil, err
			}
			return nil, os.Symlink(w.sourceFor(src, target), target)
		}
	}
	return nil, errors.New("unexpected command " + name)
}

// sourceFor is a simplified chezmoi naming: dot_ for each leading dot.
func (w *fakeWorld) sourceFor(src, target string) string {
	rel, _ := filepath.Rel(w.home, target)
	parts := strings.Split(rel, string(filepath.Separator))
	for i, p := range parts {
		if strings.HasPrefix(p, ".") {
			parts[i] = "dot_" + p[1:]
		}
	}
	return filepath.Join(append([]string{src, "home"}, parts...)...)
}

func (w *fakeWorld) env(input string, out io.Writer, tools ...string) Env {
	have := map[string]bool{}
	for _, t := range tools {
		have[t] = true
	}
	return Env{
		Config: w.cfg, Home: w.home, Cwd: w.home, In: strings.NewReader(input), Out: out, Run: w.run,
		LookPath: func(n string) (string, error) {
			if have[n] {
				return "/fake/bin/" + n, nil
			}
			return "", exec.ErrNotFound
		},
		Check: func(cfg config.Config, repo, root string, files []string, out io.Writer) (bool, error) {
			w.checked = append(w.checked, repo+":"+strings.Join(files, ","))
			w.cmds = append(w.cmds, "dots check "+strings.Join(files, " "))
			return !w.checkFails, nil
		},
	}
}

func (w *fakeWorld) file(t *testing.T, rel, content string) string {
	t.Helper()
	p := filepath.Join(w.home, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func gsCmds(cmds []string) []string {
	var out []string
	for _, c := range cmds {
		if strings.HasPrefix(c, "gs ") {
			out = append(out, c)
		}
	}
	return out
}

func TestAddPublicGitStackYes(t *testing.T) {
	w := newWorld(t)
	target := w.file(t, ".config/foo.conf", "a = 1\n")
	os.Mkdir(filepath.Join(w.pub, ".gitstack"), 0o755)
	var out bytes.Buffer
	if err := Add(w.env("public\ny\n", &out, "chezmoi", "gs"), Options{Path: "~/.config/foo.conf"}); err != nil {
		t.Fatalf("Add: %v\n%s", err, out.String())
	}
	if li, err := os.Lstat(target); err != nil || li.Mode()&os.ModeSymlink == 0 {
		t.Errorf("target isn't a symlink after apply")
	}
	want := []string{
		"gs switch -c add-foo-conf",
		"gs add home/dot_config/foo.conf",
		"gs commit -m 'foo: manage ~/.config/foo.conf'",
		"gs review create -t 'foo: manage ~/.config/foo.conf'",
	}
	if got := gsCmds(w.cmds); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("gs commands:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(w.checked) != 1 || w.checked[0] != "public:home/dot_config/foo.conf" {
		t.Errorf("checked %v", w.checked)
	}
	for _, s := range []string{rule, "is now a symlink into the repo", "Run these now?"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output lacks %q:\n%s", s, out.String())
		}
	}
	if !strings.Contains(strings.Join(w.cmds, "\n"), "chezmoi --source "+w.pub+" --config "+config.PublicChezmoiConfig()+" apply --force "+target) {
		t.Errorf("no apply --force with the public source and config in:\n%s", strings.Join(w.cmds, "\n"))
	}
}

func TestAddNoMeansNothingRuns(t *testing.T) {
	w := newWorld(t)
	w.file(t, ".zshrc", "x\n")
	os.Mkdir(filepath.Join(w.pub, ".gitstack"), 0o755)
	var out bytes.Buffer
	// not on the default branch: no switch
	// An identity of its own: the test's git has no global config, and CI's
	// Linux runners can't guess one.
	for _, args := range [][]string{
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init"},
		{"switch", "-q", "-c", "work"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", w.pub}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := Add(w.env("n\n", &out, "chezmoi", "gs"), Options{Path: filepath.Join(w.home, ".zshrc"), Where: "public"}); err != nil {
		t.Fatalf("Add: %v\n%s", err, out.String())
	}
	if got := gsCmds(w.cmds); len(got) != 0 {
		t.Errorf("gs ran without a yes: %v", got)
	}
	if strings.Contains(out.String(), "gs switch") {
		t.Errorf("offered a switch off the default branch:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "gs commit -m 'zshrc: manage ~/.zshrc'") || !strings.Contains(out.String(), "not run") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestAddPrivateUnsureWithTerms(t *testing.T) {
	w := newWorld(t)
	w.file(t, ".config/acme/cfg.toml", "x\n")
	os.WriteFile(filepath.Join(w.priv, "denylist"), []byte("# terms\n"), 0o644)
	var out bytes.Buffer
	// gs installed but the private repo isn't GitStack-backed: print git
	if err := Add(w.env("unsure\nAcmeCorp, box1.example.com\n", &out, "chezmoi", "gs"), Options{Path: "~/.config/acme/cfg.toml"}); err != nil {
		t.Fatalf("Add: %v\n%s", err, out.String())
	}
	list, _ := os.ReadFile(filepath.Join(w.priv, "denylist"))
	if want := "# terms\n\n# added with dots add ~/.config/acme/cfg.toml\nAcmeCorp\nbox1\\.example\\.com\n"; string(list) != want {
		t.Errorf("denylist = %q, want %q", list, want)
	}
	if len(gsCmds(w.cmds)) != 0 {
		t.Errorf("gs ran: %v", w.cmds)
	}
	for _, s := range []string{"going with private", "git switch -c add-cfg-toml", "git add home/dot_config/acme/cfg.toml denylist", "git commit -m 'acme: manage ~/.config/acme/cfg.toml'", "open a pull request"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output lacks %q:\n%s", s, out.String())
		}
	}
	if strings.Contains(out.String(), "Run these now?") {
		t.Errorf("offered to run git commands")
	}
	if !strings.Contains(strings.Join(w.cmds, "\n"), "--persistent-state "+config.PrivateChezmoiState()+" add") {
		t.Errorf("private add without its state file:\n%s", strings.Join(w.cmds, "\n"))
	}
	if len(w.checked) != 1 || w.checked[0] != "private:home/dot_config/acme/cfg.toml,denylist" {
		t.Errorf("checked %v", w.checked)
	}
}

func TestAddDiffersLeavesOriginal(t *testing.T) {
	w := newWorld(t)
	target := w.file(t, ".x", "x\n")
	w.differ = true
	var out bytes.Buffer
	if err := Add(w.env("", &out, "chezmoi"), Options{Path: target, Where: "public"}); err != nil {
		t.Fatalf("Add: %v\n%s", err, out.String())
	}
	if li, _ := os.Lstat(target); li.Mode()&os.ModeSymlink != 0 {
		t.Error("original replaced although the copy differs")
	}
	if strings.Contains(strings.Join(w.cmds, "\n"), " apply ") {
		t.Errorf("apply ran: %v", w.cmds)
	}
	if !strings.Contains(out.String(), "differs") {
		t.Errorf("output:\n%s", out.String())
	}
}

func TestAddRefusals(t *testing.T) {
	w := newWorld(t)
	target := w.file(t, ".config/git/config", "x\n")
	w.managed = []string{filepath.Join(w.home, ".config"), target}
	if err := Add(w.env("", io.Discard, "chezmoi"), Options{Path: target, Where: "public"}); err == nil || !strings.Contains(err.Error(), "already managed by the public repo") {
		t.Errorf("managed: err = %v", err)
	}
	w.managed = nil
	if err := Add(w.env("", io.Discard, "chezmoi"), Options{Path: "/etc/hosts", Where: "public"}); err == nil || !strings.Contains(err.Error(), "isn't inside your home folder") {
		t.Errorf("outside home: err = %v", err)
	}
	if err := Add(w.env("", io.Discard, "chezmoi"), Options{Path: "~/missing", Where: "public"}); err == nil {
		t.Error("missing file: no error")
	}
	// without chezmoi the managed check reads the repos' home/ trees
	os.WriteFile(filepath.Join(w.priv, "home", "dot_x"), []byte("x"), 0o644)
	w.file(t, ".x", "x\n")
	if err := Add(w.env("", io.Discard), Options{Path: "~/.x", Where: "public"}); err == nil || !strings.Contains(err.Error(), "private repo") {
		t.Errorf("managed by name: err = %v", err)
	}
	// and adding then needs chezmoi
	w.file(t, ".y", "y\n")
	if err := Add(w.env("", io.Discard), Options{Path: "~/.y", Where: "public"}); err == nil || !strings.Contains(err.Error(), "chezmoi isn't installed") {
		t.Errorf("no chezmoi: err = %v", err)
	}
}

func TestAddDryRun(t *testing.T) {
	w := newWorld(t)
	target := w.file(t, ".y", "y\n")
	var out bytes.Buffer
	if err := Add(w.env("", &out, "chezmoi"), Options{Path: target, Where: "private", DryRun: true}); err != nil {
		t.Fatal(err)
	}
	for _, c := range w.cmds {
		if !strings.Contains(c, " managed ") {
			t.Errorf("dry run ran %s", c)
		}
	}
	if !strings.Contains(out.String(), "dry run: would add ~/.y to the private repo") {
		t.Errorf("output:\n%s", out.String())
	}
}

// TestAddWithRealChezmoi runs the whole flow with the real chezmoi binary,
// a fake HOME and real dots check, with gs recorded rather than run. Skipped
// without chezmoi on PATH.
func TestAddWithRealChezmoi(t *testing.T) {
	chezmoi, err := exec.LookPath("chezmoi")
	if err != nil {
		t.Skip("chezmoi not on PATH")
	}
	w := newWorld(t)
	for _, d := range []string{w.pub, w.priv} {
		os.WriteFile(filepath.Join(d, ".chezmoiroot"), []byte("home\n"), 0o644)
	}
	os.MkdirAll(filepath.Dir(config.PublicChezmoiConfig()), 0o755)
	os.WriteFile(config.PublicChezmoiConfig(), []byte("mode = \"symlink\"\n"), 0o644)
	os.Mkdir(filepath.Join(w.pub, ".gitstack"), 0o755)
	target := w.file(t, ".config/tool/config.toml", "key = \"value\"\n")

	var cmds []string
	run := func(dir, name string, args ...string) ([]byte, error) {
		cmds = append(cmds, shellJoin(append([]string{filepath.Base(name)}, args...)))
		if filepath.Base(name) == "gs" {
			return nil, nil
		}
		return runCmd(dir, name, args...)
	}
	var out bytes.Buffer
	env := Env{
		Config: w.cfg, Home: w.home, Cwd: w.home, In: strings.NewReader("y\n"), Out: &out, Run: run,
		LookPath: func(n string) (string, error) {
			switch n {
			case "chezmoi":
				return chezmoi, nil
			case "gs":
				return "/fake/bin/gs", nil
			}
			return "", exec.ErrNotFound
		},
		Check: check.Files,
	}
	if err := Add(env, Options{Path: "~/.config/tool/config.toml", Where: "public"}); err != nil {
		t.Fatalf("Add: %v\n%s", err, out.String())
	}
	src := filepath.Join(w.pub, "home", "dot_config", "tool", "config.toml")
	if data, err := os.ReadFile(src); err != nil || string(data) != "key = \"value\"\n" {
		t.Fatalf("repo copy: %q %v\n%s", data, err, out.String())
	}
	dest, err := os.Readlink(target)
	if err != nil {
		t.Fatalf("target isn't a symlink: %v\n%s", err, out.String())
	}
	if dest != src {
		t.Errorf("symlink points at %s, want %s", dest, src)
	}
	if !strings.Contains(out.String(), "nothing to fix") || strings.Contains(out.String(), "✗") {
		t.Errorf("dots check output:\n%s", out.String())
	}
	if got := gsCmds(cmds); len(got) != 4 || got[1] != "gs add home/dot_config/tool/config.toml" {
		t.Errorf("gs commands: %v", got)
	}
}

// TestAddChecksBeforeLinking: dots check runs on the repo copy before chezmoi
// apply turns the original into a link.
func TestAddChecksBeforeLinking(t *testing.T) {
	w := newWorld(t)
	w.file(t, ".config/foo.conf", "a = 1\n")
	var out bytes.Buffer
	if err := Add(w.env("", &out, "chezmoi"), Options{Path: "~/.config/foo.conf", Where: "public"}); err != nil {
		t.Fatalf("Add: %v\n%s", err, out.String())
	}
	check, apply := -1, -1
	for i, c := range w.cmds {
		switch {
		case strings.HasPrefix(c, "dots check "):
			check = i
		case strings.Contains(c, " apply --force "):
			apply = i
		}
	}
	if check < 0 || apply < 0 || check > apply {
		t.Errorf("want dots check before apply:\n%s", strings.Join(w.cmds, "\n"))
	}
}

// TestAddCheckFailsRollsBack: a failed check removes only what chezmoi add
// made in the repo and leaves the original alone.
func TestAddCheckFailsRollsBack(t *testing.T) {
	w := newWorld(t)
	target := w.file(t, ".config/tool/a.conf", "a = 1\n")
	keep := filepath.Join(w.pub, "home", "dot_config", "other")
	os.MkdirAll(filepath.Dir(keep), 0o755)
	os.WriteFile(keep, []byte("there before\n"), 0o644)
	w.checkFails = true
	var out bytes.Buffer
	err := Add(w.env("", &out, "chezmoi"), Options{Path: target, Where: "public"})
	if err == nil || !strings.Contains(err.Error(), "dots check failed") {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
	if li, err := os.Lstat(target); err != nil || !li.Mode().IsRegular() {
		t.Fatalf("original isn't a regular file any more: %v", err)
	}
	if data, _ := os.ReadFile(target); string(data) != "a = 1\n" {
		t.Errorf("original changed: %q", data)
	}
	if strings.Contains(strings.Join(w.cmds, "\n"), " apply ") {
		t.Errorf("apply ran after a failed check:\n%s", strings.Join(w.cmds, "\n"))
	}
	if exists(filepath.Join(w.pub, "home", "dot_config", "tool")) {
		t.Error("the new source folder is still in the repo")
	}
	if data, err := os.ReadFile(keep); err != nil || string(data) != "there before\n" {
		t.Errorf("a file that was there before was touched: %q %v", data, err)
	}
	if !strings.Contains(out.String(), "removed the repo copy of ~/.config/tool/a.conf; the original is untouched") {
		t.Errorf("output:\n%s", out.String())
	}
}

// TestAddRollbackKeepsWhatWasThere: rollback never removes a source path
// that existed before the run, even if chezmoi add wrote to it.
func TestAddRollbackKeepsWhatWasThere(t *testing.T) {
	w := newWorld(t)
	target := w.file(t, ".x", "x\n")
	old := filepath.Join(w.pub, "home", "dot_x")
	os.WriteFile(old, []byte("x\n"), 0o644) // in the repo but not managed (say, ignored here)
	w.checkFails = true
	if err := Add(w.env("", io.Discard, "chezmoi"), Options{Path: target, Where: "public"}); err == nil {
		t.Fatal("no error")
	}
	if !exists(old) {
		t.Error("rollback removed a source file that was there before")
	}
}

// TestAddWithRealChezmoiCheckFails runs the flow with the real chezmoi and
// real dots check on a file holding a denylisted term: the original stays a
// regular file with the same content and the repo gains nothing.
func TestAddWithRealChezmoiCheckFails(t *testing.T) {
	chezmoi, err := exec.LookPath("chezmoi")
	if err != nil {
		t.Skip("chezmoi not on PATH")
	}
	w := newWorld(t)
	for _, d := range []string{w.pub, w.priv} {
		os.WriteFile(filepath.Join(d, ".chezmoiroot"), []byte("home\n"), 0o644)
	}
	os.WriteFile(filepath.Join(w.priv, "denylist"), []byte("# terms\nacme\n"), 0o644)
	os.MkdirAll(filepath.Dir(config.PublicChezmoiConfig()), 0o755)
	os.WriteFile(config.PublicChezmoiConfig(), []byte("mode = \"symlink\"\n"), 0o644)
	keep := filepath.Join(w.pub, "home", "dot_config", "keep.toml")
	os.MkdirAll(filepath.Dir(keep), 0o755)
	os.WriteFile(keep, []byte("k = 1\n"), 0o644)
	content := "host = \"build.acme.example.com\"\n"
	target := w.file(t, ".config/tool/config.toml", content)

	listRepo := func() string {
		var paths []string
		filepath.WalkDir(w.pub, func(p string, d os.DirEntry, err error) error {
			if err == nil {
				paths = append(paths, p)
			}
			return nil
		})
		return strings.Join(paths, "\n")
	}
	before := listRepo()

	var out bytes.Buffer
	env := Env{
		Config: w.cfg, Home: w.home, Cwd: w.home, In: strings.NewReader(""), Out: &out, Run: execRunner,
		LookPath: func(n string) (string, error) {
			if n == "chezmoi" {
				return chezmoi, nil
			}
			return "", exec.ErrNotFound
		},
		Check: check.Files,
	}
	err = Add(env, Options{Path: "~/.config/tool/config.toml", Where: "public"})
	if err == nil || !strings.Contains(err.Error(), "dots check failed") {
		t.Fatalf("err = %v\n%s", err, out.String())
	}
	li, err := os.Lstat(target)
	if err != nil || !li.Mode().IsRegular() {
		t.Fatalf("original isn't a regular file: %v\n%s", err, out.String())
	}
	if data, _ := os.ReadFile(target); string(data) != content {
		t.Errorf("original changed: %q", data)
	}
	if after := listRepo(); after != before {
		t.Errorf("repo changed:\nbefore:\n%s\nafter:\n%s\n%s", before, after, out.String())
	}
	for _, s := range []string{"/acme/", "  Leaks     ✗", "removed the repo copy"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("output lacks %q:\n%s", s, out.String())
		}
	}
}

// TestLookPathGitStack: dots add's gs is GitStack's, never Ghostscript.
func TestLookPathGitStack(t *testing.T) {
	dir := t.TempDir()
	gs := filepath.Join(dir, "gs")
	if err := os.WriteFile(gs, []byte("#!/bin/sh\necho 10.08.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	if p, err := lookPath("gs"); err == nil {
		t.Errorf("lookPath took Ghostscript: %s", p)
	}
	if err := os.WriteFile(gs, []byte("#!/bin/sh\necho gs version 0.22.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/bin:/usr/bin") // a new PATH, so not cached
	if p, err := lookPath("gs"); err != nil || p != gs {
		t.Errorf("lookPath = %q, %v; want %s", p, err, gs)
	}
	if _, err := lookPath("sh"); err != nil {
		t.Errorf("lookPath(sh): %v", err)
	}
}
