package initcmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

func TestParse(t *testing.T) {
	o, err := parse([]string{"--yes", "acme", "--gui=false", "--profile", "corp", "--force"})
	if err != nil {
		t.Fatal(err)
	}
	if o.user != "acme" || !o.yes || !o.gui.set || o.gui.val || o.profile != "corp" || !o.force {
		t.Errorf("parsed %+v", o)
	}
	o, _ = parse(nil)
	if o.gui.set || o.user != "" {
		t.Errorf("defaults: %+v", o)
	}
	if _, err := parse([]string{"--profile", "work"}); err == nil {
		t.Error("bad profile accepted")
	}
	if _, err := parse([]string{"a", "b"}); err == nil {
		t.Error("two users accepted")
	}
}

func TestResolveConfig(t *testing.T) {
	runtest.FakeHome(t)
	cfg, err := resolveConfig(&options{user: "acme"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PublicRemote != "https://gitstack.sh/acme/dotfiles.git" || cfg.Profile != "full" {
		t.Errorf("full defaults: %+v", cfg)
	}
	cfg, _ = resolveConfig(&options{user: "acme", profile: "corp"})
	if cfg.PublicRemote != "https://github.com/acme/dotfiles.git" {
		t.Errorf("corp should clone from GitHub: %s", cfg.PublicRemote)
	}
	cfg, _ = resolveConfig(&options{user: "acme", profile: "corp", publicRemote: "https://example.com/d.git"})
	if cfg.PublicRemote != "https://example.com/d.git" {
		t.Errorf("--public-remote ignored: %s", cfg.PublicRemote)
	}
	// An existing config is kept; a corp machine keeps its custom remote.
	runtest.Must(t, config.Save(cfg))
	cfg, _ = resolveConfig(&options{})
	if cfg.Profile != "corp" || cfg.PublicRemote != "https://example.com/d.git" {
		t.Errorf("existing config not kept: %+v", cfg)
	}
}

func TestVerifySum(t *testing.T) {
	data := []byte("binary")
	sum := fmt.Sprintf("%x", sha256.Sum256(data))
	sums := []byte("deadbeef  other\n" + sum + "  ./mise-v1-linux-x64\n")
	if err := verifySum(sums, "mise-v1-linux-x64", data); err != nil {
		t.Errorf("good sum rejected: %v", err)
	}
	if err := verifySum(sums, "mise-v1-linux-x64", []byte("tampered")); err == nil {
		t.Error("bad sum accepted")
	}
	if err := verifySum(sums, "missing", data); err == nil {
		t.Error("unlisted asset accepted")
	}
}

func TestTagFromLocation(t *testing.T) {
	tag, err := tagFromLocation("https://github.com/twpayne/chezmoi/releases/tag/v2.74.2")
	if err != nil || tag != "v2.74.2" {
		t.Errorf("got %q, %v", tag, err)
	}
	if _, err := tagFromLocation("https://github.com/x/y/releases"); err == nil {
		t.Error("no tag accepted")
	}
}

func TestReleaseAssets(t *testing.T) {
	c, m := releases["chezmoi"], releases["mise"]
	if got := c.asset("v2.74.2", "linux", "arm64"); got != "chezmoi_2.74.2_linux_arm64.tar.gz" {
		t.Errorf("chezmoi asset %s", got)
	}
	if got := c.sums("v2.74.2"); got != "chezmoi_2.74.2_checksums.txt" {
		t.Errorf("chezmoi sums %s", got)
	}
	if got := m.asset("v2026.12.4", "darwin", "arm64"); got != "mise-v2026.12.4-macos-arm64" {
		t.Errorf("mise asset %s", got)
	}
	if got := m.asset("v2026.12.4", "linux", "amd64"); got != "mise-v2026.12.4-linux-x64" {
		t.Errorf("mise asset %s", got)
	}
}

func TestUntarFile(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range map[string]string{"README.md": "r", "chezmoi": "bin", "completions/chezmoi.zsh": "c"} {
		runtest.Must(t, tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}))
		_, _ = tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	got, err := untarFile(buf.Bytes(), "chezmoi")
	if err != nil || string(got) != "bin" {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestGuessGUI(t *testing.T) {
	home := runtest.FakeHome(t)
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	switch {
	case isDarwin():
		if !guessGUI() {
			t.Error("macOS should guess gui")
		}
	default:
		if guessGUI() {
			t.Error("headless Linux guessed gui")
		}
		runtest.Must(t, os.MkdirAll(filepath.Join(home, ".local/share/omarchy"), 0o755))
		if !guessGUI() {
			t.Error("Omarchy should guess gui")
		}
	}
}

// fixture makes a bare public repo with a chezmoi source using the
// contract's prompts.
func fixture(t *testing.T) *runtest.Remote {
	t.Helper()
	r := runtest.NewRemote(t)
	r.Commit(t, ".chezmoiroot", "home\n")
	r.Commit(t, "home/.chezmoi.toml.tmpl", `{{- $gui := promptBoolOnce . "gui" "gui" -}}
{{- $profile := promptStringOnce . "profile" "profile" -}}
{{- $sk := promptStringOnce . "signing_key" "signing_key" "" -}}
{{- $name := promptStringOnce . "name" "name" "acme" -}}
mode = "symlink"
[data]
gui = {{ $gui }}
profile = {{ $profile | quote }}
signing_key = {{ $sk | quote }}
name = {{ $name | quote }}
`)
	r.Commit(t, "home/dot_zshrc", "source ~/.config/zsh/*.zsh\n")
	r.Commit(t, "home/dot_config/zsh/10-a.zsh", "alias a=b\n")
	r.Commit(t, "home/dot_config/git/config", "[pull]\n\tff = only\n")
	r.Commit(t, "home/dot_identity.tmpl", "{{ .name }} {{ .profile }} {{ .gui }}\n")
	return r
}

func TestInitFullWithChezmoi(t *testing.T) {
	cz, ok1 := run.Look("chezmoi")
	ms, ok2 := run.Look("mise")
	if !ok1 || !ok2 {
		t.Skip("needs chezmoi and mise on PATH (dots init would otherwise install them)")
	}
	home := runtest.FakeHome(t)
	remote := fixture(t)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	// Only the tools needed: no gh, gs, op or claude from the real machine.
	t.Setenv("PATH", strings.Join([]string{filepath.Dir(cz), filepath.Dir(ms), filepath.Dir(gitPath), "/usr/bin", "/bin"}, string(os.PathListSeparator)))
	runtest.Write(t, filepath.Join(home, ".zshrc"), "mine\n")

	args := []string{"acme", "--yes", "--gui=false", "--public-remote", remote.Bare, "--private-remote", filepath.Join(home, "nope.git")}
	if code := Main(args); code != 0 {
		t.Fatalf("dots init exited %d", code)
	}
	cfg, exists, err := config.Load()
	if err != nil || !exists || cfg.User != "acme" || cfg.Profile != "full" {
		t.Fatalf("config: %+v %v %v", cfg, exists, err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".zshrc")); string(b) != "mine\n" {
		t.Error("the user's .zshrc was changed")
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".identity")); string(b) != "acme full false\n" {
		t.Errorf(".identity = %q", b)
	}
	if _, err := os.Lstat(cfg.PrivateDir); !os.IsNotExist(err) {
		t.Error("private dir created although the clone failed")
	}
	// Idempotent: a second run succeeds and changes nothing.
	if code := Main(args); code != 0 {
		t.Fatalf("second dots init exited %d", code)
	}
}

// TestInitRefusesForeignChezmoi: chezmoi's default config belongs to another
// chezmoi setup, so dots init stops unless --force, which moves it aside.
func TestInitRefusesForeignChezmoi(t *testing.T) {
	cz, ok1 := run.Look("chezmoi")
	ms, ok2 := run.Look("mise")
	if !ok1 || !ok2 {
		t.Skip("needs chezmoi and mise on PATH (dots init would otherwise install them)")
	}
	home := runtest.FakeHome(t)
	remote := fixture(t)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("PATH", strings.Join([]string{filepath.Dir(cz), filepath.Dir(ms), filepath.Dir(gitPath), "/usr/bin", "/bin"}, string(os.PathListSeparator)))
	runtest.Write(t, filepath.Join(home, ".local/share/chezmoi/dot_zshrc"), "theirs\n")
	chezmoiToml := filepath.Join(home, ".config/chezmoi/chezmoi.toml")
	runtest.Write(t, chezmoiToml, "[data]\n  email = \"me@example.com\"\n")

	args := []string{"acme", "--yes", "--gui=false", "--no-private", "--public-remote", remote.Bare}
	if code := Main(args); code != 1 {
		t.Fatalf("dots init exited %d, want 1", code)
	}
	if b, _ := os.ReadFile(chezmoiToml); string(b) != "[data]\n  email = \"me@example.com\"\n" {
		t.Fatalf("the other setup's config was changed: %q", b)
	}
	if _, err := os.Lstat(filepath.Join(home, ".zshrc")); !os.IsNotExist(err) {
		t.Fatal("applied although init refused")
	}
	if code := Main(append(args, "--force")); code != 0 {
		t.Fatalf("dots init --force exited %d", code)
	}
	if b, _ := os.ReadFile(chezmoiToml + ".before-dots"); !strings.Contains(string(b), "me@example.com") {
		t.Errorf("old config not kept as .before-dots: %q", b)
	}
	if b, _ := os.ReadFile(chezmoiToml); !strings.Contains(string(b), `mode = "symlink"`) || !strings.Contains(string(b), "sourceDir = ") {
		t.Errorf("new config = %q", b)
	}
	// The other setup's source folder is still there, but the config now
	// names this repo: a second run goes ahead.
	if code := Main(args); code != 0 {
		t.Fatalf("second dots init exited %d", code)
	}
	if b, _ := os.ReadFile(chezmoiToml); strings.Count(string(b), "sourceDir = ") != 1 {
		t.Errorf("config after the second run = %q", b)
	}
}

func TestInitCorp(t *testing.T) {
	home := runtest.FakeHome(t)
	remote := fixture(t)
	t.Setenv("PATH", "/usr/bin:/bin")
	runtest.Write(t, filepath.Join(home, ".config/git/config"), "[user]\n\tname = corp\n")

	if code := Main([]string{"acme", "--profile", "corp", "--dry-run", "--public-remote", remote.Bare}); code != 0 {
		t.Fatalf("dry run exited %d", code)
	}
	if _, err := os.Lstat(filepath.Join(home, "dotfiles")); !os.IsNotExist(err) {
		t.Fatal("dry run cloned")
	}
	if code := Main([]string{"acme", "--profile", "corp", "--public-remote", remote.Bare}); code != 0 {
		t.Fatalf("exited %d", code)
	}
	if d, err := os.Readlink(filepath.Join(home, ".zshrc")); err != nil || !strings.HasSuffix(d, "home/dot_zshrc") {
		t.Errorf(".zshrc link %q %v", d, err)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".config/git/config")); !strings.Contains(string(b), "corp") {
		t.Error("corp's git config replaced")
	}
	cfg, _, _ := config.Load()
	if cfg.Profile != "corp" || cfg.PublicRemote != remote.Bare {
		t.Errorf("config %+v", cfg)
	}
	for _, p := range []string{".config/chezmoi", ".local/bin", "dotfiles-private"} {
		if _, err := os.Lstat(filepath.Join(home, p)); !os.IsNotExist(err) {
			t.Errorf("corp created %s", p)
		}
	}
	// Again: fine.
	if code := Main([]string{"--profile", "corp"}); code != 0 {
		t.Fatalf("second run exited %d", code)
	}
}

func isDarwin() bool { return runtime.GOOS == "darwin" }

// TestClonePrivateThroughGH: private_remote has no credentials, so dots
// falls back to GitHub through gh. A fake gh says it is logged in, and git's
// insteadOf sends the GitHub URL to a local bare repo.
func TestClonePrivateThroughGH(t *testing.T) {
	home := runtest.FakeHome(t)
	remote := runtest.NewRemote(t)
	bin := filepath.Join(home, "bin")
	runtest.Write(t, filepath.Join(bin, "gh"), "#!/bin/sh\nexit 0\n")
	runtest.Must(t, os.Chmod(filepath.Join(bin, "gh"), 0o755))
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+filepath.Dir(gitPath)+":/usr/bin:/bin")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "url."+remote.Bare+".insteadOf")
	t.Setenv("GIT_CONFIG_VALUE_0", "https://github.com/acme/dotfiles-private.git")

	cfg := config.Defaults("acme")
	cfg.PrivateRemote = filepath.Join(home, "no-such-remote.git")
	if !clonePrivate(&options{yes: true}, cfg) {
		t.Fatal("clonePrivate failed")
	}
	if got := runtest.Git(t, cfg.PrivateDir, "remote", "get-url", "origin"); got != cfg.PrivateRemote {
		t.Errorf("origin = %s", got)
	}
	if got := runtest.Git(t, cfg.PrivateDir, "config", "remote.github.url"); got != "https://github.com/acme/dotfiles-private.git" {
		t.Errorf("github remote = %s", got)
	}
	helpers := runtest.Git(t, cfg.PrivateDir, "config", "--local", "--get-all", "credential.https://github.com.helper")
	if !strings.HasSuffix(helpers, "gh auth git-credential") {
		t.Errorf("credential helpers = %q", helpers)
	}
	// Running again only fetches.
	if !clonePrivate(&options{yes: true}, cfg) {
		t.Error("second clonePrivate failed")
	}
}

// TestDownloadRelease downloads the real chezmoi and mise releases into a
// fake home and checks their checksums. It needs the network, so it runs
// only with DOT_TEST_DOWNLOAD=1.
func TestDownloadRelease(t *testing.T) {
	if os.Getenv("DOT_TEST_DOWNLOAD") != "1" {
		t.Skip("set DOT_TEST_DOWNLOAD=1 to download real releases")
	}
	home := runtest.FakeHome(t)
	for _, tool := range []string{"chezmoi", "mise"} {
		if err := downloadRelease(ui.New(io.Discard), tool); err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		p := filepath.Join(home, ".local", "bin", tool)
		out, err := exec.Command(p, "--version").CombinedOutput()
		if err != nil {
			t.Fatalf("%s --version: %v\n%s", tool, err, out)
		}
		t.Logf("%s", out)
		if err := downloadRelease(ui.New(io.Discard), tool); err == nil {
			t.Errorf("%s: second download overwrote the existing binary", tool)
		}
	}
}

// TestExistingFastForwards: an existing clone that is clean and on its default
// branch is moved up to its upstream, so init applies current files; anything
// else is left alone, and --dry-run only says what it would do.
func TestUseRepoHooks(t *testing.T) {
	home := runtest.FakeHome(t)
	remote := runtest.NewRemote(t)
	dir := filepath.Join(home, "dotfiles")
	remote.Clone(t, dir)
	hooksPath := func() string {
		out, _ := run.Runner{Dir: dir}.Output("git", "config", "--local", "--get", "core.hooksPath")
		return strings.TrimSpace(out)
	}

	useRepoHooks(ui.New(io.Discard), "dotfiles", dir, false)
	if got := hooksPath(); got != "" {
		t.Fatalf("no hooks/pre-commit: hooksPath %q, want unset", got)
	}
	runtest.Write(t, filepath.Join(dir, "hooks", "pre-commit"), "#!/bin/sh\n")
	useRepoHooks(ui.New(io.Discard), "dotfiles", dir, true)
	if got := hooksPath(); got != "" {
		t.Fatalf("dry run set hooksPath %q", got)
	}
	useRepoHooks(ui.New(io.Discard), "dotfiles", dir, false)
	if got := hooksPath(); got != "hooks" {
		t.Fatalf("hooksPath %q, want hooks", got)
	}
	runtest.Git(t, dir, "config", "--local", "core.hooksPath", "elsewhere")
	useRepoHooks(ui.New(io.Discard), "dotfiles", dir, false)
	if got := hooksPath(); got != "elsewhere" {
		t.Fatalf("an existing hooksPath was changed to %q", got)
	}
}

func TestExistingFastForwards(t *testing.T) {
	home := runtest.FakeHome(t)
	remote := runtest.NewRemote(t)
	dir := filepath.Join(home, "dotfiles")
	remote.Clone(t, dir)
	head := func() string { return strings.TrimSpace(runtest.Git(t, dir, "rev-parse", "HEAD")) }

	remote.Commit(t, "a", "1")
	runtest.Git(t, dir, "fetch", "--quiet")
	before := head()
	ok, err := existing(&options{dryRun: true}, "dotfiles", dir)
	if !ok || err != nil {
		t.Fatalf("existing (dry run): %v %v", ok, err)
	}
	if head() != before {
		t.Fatal("dry run moved the branch")
	}

	remote.Commit(t, "b", "2")
	if ok, err := existing(&options{}, "dotfiles", dir); !ok || err != nil {
		t.Fatalf("existing: %v %v", ok, err)
	}
	if n, _ := run.Behind(dir); n != 0 || head() == before {
		t.Fatalf("not fast-forwarded (behind %d)", n)
	}

	// An untracked file doesn't stop it.
	remote.Commit(t, "u", "4")
	runtest.Write(t, filepath.Join(dir, "local-zshrc.sh"), "mine\n")
	if ok, err := existing(&options{}, "dotfiles", dir); !ok || err != nil {
		t.Fatalf("existing (untracked): %v %v", ok, err)
	}
	if n, _ := run.Behind(dir); n != 0 {
		t.Errorf("untracked file stopped the fast-forward (behind %d)", n)
	}

	// A dirty tree is fetched but not moved.
	remote.Commit(t, "c", "3")
	runtest.Write(t, filepath.Join(dir, "a"), "local edit\n")
	if ok, err := existing(&options{}, "dotfiles", dir); !ok || err != nil {
		t.Fatalf("existing (dirty): %v %v", ok, err)
	}
	if n, _ := run.Behind(dir); n != 1 {
		t.Errorf("dirty clone was moved (behind %d)", n)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a")); string(b) != "local edit\n" {
		t.Error("local edit lost")
	}
}

// TestInitArgs: chezmoi init may prompt only in an interactive, real run. A
// dry run never prompts, even on a terminal, and neither does --yes or a run
// without a terminal. The signing key is never forced: its prompt has its own
// default (the key git already has), and forcing it empty would wipe that key
// on every --yes run.
func TestInitArgs(t *testing.T) {
	cfg := config.Defaults("acme")
	noPrompt := func(args []string) bool {
		s := strings.Join(args, " ")
		return strings.Contains(s, "--no-tty") && strings.Contains(s, "--promptDefaults")
	}
	for _, c := range []struct {
		name     string
		o        options
		tty      bool
		noPrompt bool
	}{
		{"interactive", options{}, true, false},
		{"dry run on a terminal", options{dryRun: true}, true, true},
		{"--yes", options{yes: true}, true, true},
		{"no terminal", options{}, false, true},
	} {
		got := initArgs(&c.o, cfg, false, c.tty)
		if noPrompt(got) != c.noPrompt {
			t.Errorf("%s: %v", c.name, got)
		}
		if strings.Contains(strings.Join(got, " "), "signing_key") {
			t.Errorf("%s: signing_key forced: %v", c.name, got)
		}
	}
	if got := strings.Join(initArgs(&options{}, cfg, true, true), " "); got != "init --promptBool gui=true --promptString profile=full" {
		t.Errorf("interactive args = %s", got)
	}
}

// captureStdout returns what f prints to os.Stdout (child processes
// included).
func captureOutput(t *testing.T, f func()) string {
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
	defer func() { os.Stdout = old }()
	f()
	w.Close()
	os.Stdout = old
	return <-done
}

// files lists every path under dir.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	runtest.Must(t, filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
		out = append(out, p)
		return err
	}))
	return out
}

// noChezmoi sets up a fake home with the public repo cloned and a PATH
// without chezmoi, and points TMPDIR at a folder the test can check. It
// returns the init arguments and TMPDIR.
func noChezmoi(t *testing.T) (args []string, tmp string) {
	t.Helper()
	home := runtest.FakeHome(t)
	remote := fixture(t)
	remote.Clone(t, filepath.Join(home, "dotfiles"))
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("PATH", filepath.Dir(gitPath)+":/usr/bin:/bin")
	t.Setenv("DOT_CHEZMOI", "")
	if run.Has("chezmoi") {
		t.Skip("chezmoi is in /usr/bin or /bin")
	}
	tmp = t.TempDir()
	t.Setenv("TMPDIR", tmp)
	return []string{"acme", "--dry-run", "-v", "--gui=false", "--no-private", "--public-remote", remote.Bare}, tmp
}

// TestDryRunFetchesChezmoi: without chezmoi, a dry run fetches it into a
// temporary folder to show the plan, writes nothing else, and removes it.
func TestDryRunFetchesChezmoi(t *testing.T) {
	binary, ok := run.Look("chezmoi")
	if !ok {
		t.Skip("needs a chezmoi binary to stand in for the download")
	}
	args, tmp := noChezmoi(t)
	var fetchedTo string
	defer func(f func(string) (string, error)) { fetchChezmoi = f }(fetchChezmoi)
	fetchChezmoi = func(dir string) (string, error) {
		fetchedTo = dir
		data, err := os.ReadFile(binary)
		if err != nil {
			return "", err
		}
		p := filepath.Join(dir, "chezmoi")
		return p, os.WriteFile(p, data, 0o755)
	}
	// An existing chezmoi config keeps its answers and isn't rewritten.
	home := os.Getenv("HOME")
	czConfig := filepath.Join(home, ".config/chezmoi/chezmoi.toml")
	mine := "sourceDir = \"" + filepath.Join(home, "dotfiles") + "\"\n[data]\n  name = \"box1\"\n"
	runtest.Write(t, czConfig, mine)
	before := files(t, home)
	var code int
	out := captureOutput(t, func() { code = Main(args) })
	if code != 0 {
		t.Fatalf("dry run exited %d:\n%s", code, out)
	}
	if !strings.HasPrefix(fetchedTo, tmp) {
		t.Errorf("fetched into %q, not a temporary folder", fetchedTo)
	}
	if !strings.Contains(out, "fetched chezmoi into a temporary folder for this dry run") {
		t.Errorf("didn't say chezmoi was fetched for the dry run:\n%s", out)
	}
	if !strings.Contains(out, "Files     · would update ") {
		t.Errorf("no plan:\n%s", out)
	}
	if !strings.Contains(out, "+box1 full false") {
		t.Errorf("the plan didn't keep the existing answers:\n%s", out)
	}
	if b, _ := os.ReadFile(czConfig); string(b) != mine {
		t.Errorf("dry run rewrote the chezmoi config: %q", b)
	}
	if left := files(t, tmp); len(left) != 1 {
		t.Errorf("temporary files left behind: %v", left)
	}
	had := map[string]bool{}
	for _, p := range before {
		had[p] = true
	}
	for _, p := range files(t, home) {
		if !had[p] {
			t.Errorf("dry run created %s", p)
		}
	}
	if os.Getenv("DOT_CHEZMOI") != "" || run.Has("chezmoi") {
		t.Error("the fetched chezmoi outlived the dry run")
	}
}

// TestDryRunFetchFails: when chezmoi can't be fetched, the dry run says that
// installing it is the first change.
func TestDryRunFetchFails(t *testing.T) {
	args, tmp := noChezmoi(t)
	defer func(f func(string) (string, error)) { fetchChezmoi = f }(fetchChezmoi)
	fetchChezmoi = func(string) (string, error) { return "", fmt.Errorf("no network") }
	var code int
	out := captureOutput(t, func() { code = Main(args) })
	if code != 0 {
		t.Fatalf("dry run exited %d:\n%s", code, out)
	}
	for _, want := range []string{"no network", "installing chezmoi is the first change", "dry run after that shows the rest"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if left := files(t, tmp); len(left) != 1 {
		t.Errorf("temporary files left behind: %v", left)
	}
}

// TestArchPlan: with pacman updates pending, installing with pacman -S would
// be a partial upgrade, so chezmoi and mise come from their releases and git
// (which has none) waits for the upgrade.
func TestArchPlan(t *testing.T) {
	pkgs, dl, err := archPlan([]string{"chezmoi", "mise"}, 0)
	if err != nil || strings.Join(pkgs, " ") != "chezmoi mise" || len(dl) != 0 {
		t.Errorf("no updates: %v %v %v", pkgs, dl, err)
	}
	pkgs, dl, err = archPlan([]string{"chezmoi", "mise"}, 3)
	if err != nil || len(pkgs) != 0 || strings.Join(dl, " ") != "chezmoi mise" {
		t.Errorf("updates pending: %v %v %v", pkgs, dl, err)
	}
	if _, _, err = archPlan([]string{"git", "chezmoi"}, 3); err == nil || !strings.Contains(err.Error(), "pacman -Syu") {
		t.Errorf("git with updates pending: %v", err)
	}
}

func TestCountLines(t *testing.T) {
	if n := countLines("a 1 -> 2\nb 3 -> 4\n\n"); n != 2 {
		t.Errorf("countLines = %d", n)
	}
	if n := countLines(""); n != 0 {
		t.Errorf("countLines(\"\") = %d", n)
	}
}
