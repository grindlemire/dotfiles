package check

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// binaryContent holds a denylisted term on line 2 and a fake token on line 3.
var binaryContent = "header\nsee acme here\nexport GH=" + fake("ghp_", rnd, "abcd") + "\n"

// TestStagedContentGitCallsBinary: whatever makes git treat a staged file as
// binary, its content is still checked.
func TestStagedContentGitCallsBinary(t *testing.T) {
	for _, tc := range []struct {
		name  string
		file  string
		data  string
		setup func(t *testing.T, pub string)
	}{
		{"committed .gitattributes -diff", "docs/data.dat", binaryContent, func(t *testing.T, pub string) {
			write(t, pub, ".gitattributes", "*.dat -diff\n")
			commitAll(t, pub, "attributes")
		}},
		{".git/info/attributes binary", "docs/data.dat", binaryContent, func(t *testing.T, pub string) {
			write(t, pub, ".git/info/attributes", "*.dat binary\n")
		}},
		{"global core.attributesFile", "docs/data.dat", binaryContent, func(t *testing.T, pub string) {
			dir := t.TempDir()
			write(t, dir, "attributes", "*.dat -diff\n")
			write(t, dir, "gitconfig", "[core]\n\tattributesFile = "+filepath.Join(dir, "attributes")+"\n")
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
		}},
		{"diff driver marked binary", "docs/data.dat", binaryContent, func(t *testing.T, pub string) {
			write(t, pub, ".git/info/attributes", "*.dat diff=hide\n")
			gitT(t, pub, "config", "diff.hide.binary", "true")
		}},
		{"textconv that hides content", "docs/data.dat", binaryContent, func(t *testing.T, pub string) {
			write(t, pub, ".git/info/attributes", "*.dat diff=hide\n")
			gitT(t, pub, "config", "diff.hide.textconv", "true")
		}},
		{"NUL byte", "docs/blob.bin", "head\x00er\n" + strings.TrimPrefix(binaryContent, "header\n"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t)
			pub, _, cfg := fixture(t)
			if tc.setup != nil {
				tc.setup(t, pub)
			}
			write(t, pub, tc.file, tc.data)
			gitT(t, pub, "add", "--", tc.file)
			ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub})
			if ok {
				t.Fatalf("passed:\n%s", out)
			}
			wantLines(t, out,
				tc.file+":2: /acme/",
				tc.file+":3: GitHub token: ghp_",
				"leak check FAILED (1)",
				"secret scan (built-in patterns) FAILED (1)",
			)
		})
	}
}

func TestRangeContentGitCallsBinary(t *testing.T) {
	isolate(t)
	pub, _, cfg := fixture(t)
	write(t, pub, ".gitattributes", "*.dat -diff\n")
	commitAll(t, pub, "attributes")
	base := strings.TrimSpace(gitT(t, pub, "rev-parse", "HEAD"))
	write(t, pub, "docs/data.dat", binaryContent)
	write(t, pub, "docs/blob.bin", "\x00\nacme\n")
	commitAll(t, pub, "data")
	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub, Mode: "range", Range: base + "..HEAD"})
	if ok {
		t.Fatalf("passed:\n%s", out)
	}
	wantLines(t, out, "docs/data.dat:2: /acme/", "docs/blob.bin:2: /acme/", "docs/data.dat:3: GitHub token")
}

func TestWholeFileModesCheckBinaryContent(t *testing.T) {
	isolate(t)
	pub, _, cfg := fixture(t)
	write(t, pub, "home/dot_blob", "\x00\x01\nacme\n")
	ok, out := runCheck(t, Options{Config: cfg, Repo: "public", Root: pub, Mode: "files", Files: []string{"home/dot_blob"}})
	if ok {
		t.Fatalf("passed:\n%s", out)
	}
	wantLines(t, out, "home/dot_blob:2: /acme/")
}

// TestReadBinary covers the fallback for a file git still reports as binary:
// the whole staged blob is checked, path included, and content that can't
// be read is an error rather than a pass.
func TestReadBinary(t *testing.T) {
	isolate(t)
	pub, _, cfg := fixture(t)
	write(t, pub, "docs/acme.bin", "staged acme\n")
	gitT(t, pub, "add", "-A")
	write(t, pub, "docs/acme.bin", "working tree only\n")

	cs := &changeSet{mode: "staged", root: pub, files: []*changedFile{{path: "docs/acme.bin", added: true, binary: true}}}
	if err := cs.readBinary(); err != nil {
		t.Fatal(err)
	}
	if len(cs.files[0].lines) != 1 || cs.files[0].lines[0].text != "staged acme" {
		t.Fatalf("lines = %+v, want the staged blob", cs.files[0].lines)
	}
	terms, err := LoadDenylist(filepath.Join(cfg.PrivateDir, "denylist"))
	if err != nil {
		t.Fatal(err)
	}
	hits := leakCheck(terms, cs)
	if len(hits) != 2 || hits[0].Line != 0 || hits[1].Line != 1 {
		t.Errorf("hits = %+v, want the path and line 1", hits)
	}

	cs = &changeSet{mode: "staged", root: pub, files: []*changedFile{{path: "docs/missing.bin", binary: true}}}
	if err := cs.readBinary(); err == nil || !strings.Contains(err.Error(), "can't be read") {
		t.Errorf("unreadable content: err = %v", err)
	}
}

// TestPreCommitHook runs hooks/pre-commit in a temp repo with a fake HOME:
// the shell fallback (no dots on PATH, a dots that isn't ours, or only
// Graphviz's dot) catches terms in content git calls binary, and our dots is
// handed the check when it is on PATH.
func TestPreCommitHook(t *testing.T) {
	hook, err := filepath.Abs(filepath.Join("..", "..", "..", "hooks", "pre-commit"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hook); err != nil {
		t.Skipf("no hook: %v", err)
	}
	isolate(t, "bash", "grep", "tr", "cut", "sed")
	bin := strings.Split(os.Getenv("PATH"), string(os.PathListSeparator))[0]
	bash := filepath.Join(bin, "bash")

	home := resolve(t.TempDir())
	t.Setenv("HOME", home)
	write(t, home, "dotfiles-private/denylist", "# terms\nacme\nbox1\\.example\\.com\n")

	runHook := func(t *testing.T, repo string) (int, string) {
		t.Helper()
		cmd := exec.Command(bash, hook)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode(), string(out)
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, string(out)
	}
	repoWith := func(t *testing.T, setup func(repo string)) string {
		t.Helper()
		repo := newRepo(t)
		write(t, repo, "README.md", "hello\n")
		if setup != nil {
			setup(repo)
		}
		commitAll(t, repo, "init")
		return repo
	}

	cases := []struct {
		name  string
		file  string
		data  string
		setup func(repo string)
	}{
		{"plain text", "notes.txt", "x\nsee acme\n", nil},
		{"committed .gitattributes -diff", "data.dat", "x\nsee acme\n", func(repo string) {
			write(t, repo, ".gitattributes", "*.dat -diff\n")
		}},
		{".git/info/attributes binary", "data.dat", "x\nsee acme\n", func(repo string) {
			write(t, repo, ".git/info/attributes", "*.dat binary\n")
		}},
		{"global core.attributesFile", "data.dat", "x\nsee acme\n", func(repo string) {
			dir := t.TempDir()
			write(t, dir, "attributes", "*.dat -diff\n")
			write(t, dir, "gitconfig", "[core]\n\tattributesFile = "+filepath.Join(dir, "attributes")+"\n")
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
		}},
		{"NUL byte", "blob.bin", "\x00\x01\nsee acme\n", nil},
	}
	for _, tc := range cases {
		t.Run("fallback/"+tc.name, func(t *testing.T) {
			repo := repoWith(t, tc.setup)
			write(t, repo, tc.file, tc.data)
			gitT(t, repo, "add", "--", tc.file)
			code, out := runHook(t, repo)
			if code != 1 || !strings.Contains(out, "see acme") {
				t.Errorf("exit %d, want 1 naming the line:\n%s", code, out)
			}
		})
	}
	t.Run("fallback/clean", func(t *testing.T) {
		repo := repoWith(t, nil)
		write(t, repo, "ok.dat", "\x00nothing private\n")
		gitT(t, repo, "add", "-A")
		if code, out := runHook(t, repo); code != 0 {
			t.Errorf("exit %d, want 0:\n%s", code, out)
		}
	})
	t.Run("fallback/path", func(t *testing.T) {
		repo := repoWith(t, nil)
		write(t, repo, "acme.txt", "fine\n")
		gitT(t, repo, "add", "-A")
		if code, out := runHook(t, repo); code != 1 || !strings.Contains(out, "acme.txt") {
			t.Errorf("exit %d, want 1 naming the path:\n%s", code, out)
		}
	})

	// Graphviz's dot is not ours and the hook never calls it: the shell
	// check still runs
	t.Run("graphviz dot on PATH", func(t *testing.T) {
		write(t, bin, "dot", "#!/bin/sh\necho 'dot called' >&2\nexit 9\n")
		os.Chmod(filepath.Join(bin, "dot"), 0o755)
		defer os.Remove(filepath.Join(bin, "dot"))
		repo := repoWith(t, nil)
		write(t, repo, "blob.bin", "\x00\nsee acme\n")
		gitT(t, repo, "add", "-A")
		if code, out := runHook(t, repo); code != 1 || !strings.Contains(out, "see acme") || strings.Contains(out, "dot called") {
			t.Errorf("exit %d, want the shell check's 1:\n%s", code, out)
		}
	})

	// a dots that isn't ours (prints nothing on stdout for `dots version`
	// and fails): the shell check still runs
	t.Run("other dots on PATH", func(t *testing.T) {
		write(t, bin, "dots", "#!/bin/sh\necho 'Error: dots: option -- unrecognized' >&2\nexit 2\n")
		os.Chmod(filepath.Join(bin, "dots"), 0o755)
		defer os.Remove(filepath.Join(bin, "dots"))
		repo := repoWith(t, nil)
		write(t, repo, "blob.bin", "\x00\nsee acme\n")
		gitT(t, repo, "add", "-A")
		if code, out := runHook(t, repo); code != 1 || !strings.Contains(out, "see acme") {
			t.Errorf("exit %d, want the shell check's 1:\n%s", code, out)
		}
	})

	// our dots: the hook hands over to dots check --staged and keeps its exit
	t.Run("dots on PATH", func(t *testing.T) {
		script := "#!/bin/sh\nif [ \"$1\" = version ]; then echo 'dots v1.2.3'; exit 0; fi\n" +
			"echo \"dots called: $*\"\nexit 7\n"
		write(t, bin, "dots", script)
		os.Chmod(filepath.Join(bin, "dots"), 0o755)
		defer os.Remove(filepath.Join(bin, "dots"))
		repo := repoWith(t, nil)
		write(t, repo, "notes.txt", "fine\n")
		gitT(t, repo, "add", "-A")
		code, out := runHook(t, repo)
		if code != 7 || !strings.Contains(out, "dots called: check --staged") {
			t.Errorf("exit %d, want dots' 7:\n%s", code, out)
		}
	})
}
