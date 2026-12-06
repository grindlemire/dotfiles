package check

import (
	"bufio"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
)

func TestConvertERE(t *testing.T) {
	tests := []struct {
		in, out string
		err     bool
	}{
		{in: `acme`, out: `acme`},
		{in: `a\.b`, out: `a\.b`},
		{in: `[\.]x`, out: `[\\.]x`},
		{in: `[]a]`, out: `[\]a]`},
		{in: `[^]a]`, out: `[^\]a]`},
		{in: `[[:alpha:]]+`, out: `[[:alpha:]]+`},
		{in: `\<box1\>`, out: `\bbox1\b`},
		{in: `[[:<:]]box1[[:>:]]`, out: `\bbox1\b`},
		{in: `(^|[^a-z])tool([^a-z]|$)`, out: `(^|[^a-z])tool([^a-z]|$)`},
		{in: `[a[]`, out: `[a\[]`},
		{in: `(a)\1`, err: true},
		{in: `[abc`, err: true},
		{in: `abc\`, err: true},
	}
	for _, tt := range tests {
		got, err := ConvertERE(tt.in)
		if (err != nil) != tt.err {
			t.Errorf("ConvertERE(%q) error = %v, want error %v", tt.in, err, tt.err)
			continue
		}
		if !tt.err && got != tt.out {
			t.Errorf("ConvertERE(%q) = %q, want %q", tt.in, got, tt.out)
		}
	}
}

func TestDenylistMatching(t *testing.T) {
	list := `# comment
   # indented comment

acme
box1\.example\.com
(^|[^a-z])tool([^a-z]|$)
10\.99\.
\<word\>
`
	terms, err := ParseDenylist([]byte(list), "denylist")
	if err != nil {
		t.Fatal(err)
	}
	if len(terms) != 5 {
		t.Fatalf("got %d terms, want 5", len(terms))
	}
	if terms[0].Line != 4 {
		t.Errorf("first term on line %d, want 4", terms[0].Line)
	}
	match := func(s string) bool {
		for _, tt := range terms {
			if tt.Match(s) {
				return true
			}
		}
		return false
	}
	for s, want := range map[string]bool{
		"works at ACME corp":        true,
		"ssh box1.example.com":      true,
		"ssh box1xexample.com":      false,
		"the Tool here":             true,
		"TOOL":                      true,
		"tools":                     false,
		"mytool":                    false,
		"XTOOL":                     false, // [^a-z] excludes A-Z too under -i
		"my-tool.lua":               true,
		"addr 10.99.1.2":            true,
		"addr 110.99.1.2":           true, // grep matches substrings too
		"a word here":               true,
		"swordfish":                 false,
		"nothing to see":            false,
		"Acme/something/README.md":  true,
		"path/to/box1.EXAMPLE.COM/": true,
	} {
		if got := match(s); got != want {
			t.Errorf("match(%q) = %v, want %v", s, got, want)
		}
	}

	if _, err := ParseDenylist([]byte("ok\n(a)\\1\n"), "denylist"); err == nil || !strings.Contains(err.Error(), "denylist:2") {
		t.Errorf("bad line: err = %v, want one naming denylist:2", err)
	}
}

// realRepos returns the public and private repos the tests may read: the
// DOT_TEST_PUBLIC and DOT_TEST_PRIVATE env vars, else dots' config. Missing
// ones are "".
func realRepos(t *testing.T) (pub, priv string) {
	t.Helper()
	pub, priv = os.Getenv("DOT_TEST_PUBLIC"), os.Getenv("DOT_TEST_PRIVATE")
	if pub == "" || priv == "" {
		if cfg, _, err := config.Load(); err == nil {
			if pub == "" {
				pub = cfg.PublicDir
			}
			if priv == "" {
				priv = cfg.PrivateDir
			}
		}
	}
	exists := func(p string) string {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			return p
		}
		return ""
	}
	return exists(pub), exists(priv)
}

// corpus is every text line of every file in the given working trees, plus
// upper- and lower-cased copies.
func corpus(t *testing.T, dirs ...string) []string {
	t.Helper()
	var lines []string
	for _, d := range dirs {
		if d == "" {
			continue
		}
		files, err := worktreeFiles(d)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			lines = append(lines, f)
			data, err := os.ReadFile(filepath.Join(d, f))
			if err != nil || isBinary(data) {
				continue
			}
			for _, l := range splitLines(data) {
				lines = append(lines, l.text, strings.ToUpper(l.text), strings.ToLower(l.text))
			}
		}
	}
	return lines
}

// TestRealDenylistBehavesLikeGrep compiles every line of the real denylist
// and checks that each term matches exactly the lines `grep -iE` matches, over
// all the content of both repos. Skipped when the private repo isn't here.
func TestRealDenylistBehavesLikeGrep(t *testing.T) {
	pub, priv := realRepos(t)
	if priv == "" {
		t.Skip("private repo not available")
	}
	list := filepath.Join(priv, "denylist")
	data, err := os.ReadFile(list)
	if err != nil {
		t.Skip("no denylist")
	}
	terms, err := ParseDenylist(data, list)
	if err != nil {
		t.Fatalf("real denylist: %v", err)
	}
	grep, err := exec.LookPath("grep")
	if err != nil {
		t.Skip("grep not found")
	}
	lines := corpus(t, pub, priv)
	lines = append(lines, "", "-", "+x", "x_y", "UPPER lower", "a.b.c", "1.2.3.4")
	file := filepath.Join(t.TempDir(), "corpus")
	var buf bytes.Buffer
	for _, l := range lines {
		buf.WriteString(strings.ReplaceAll(l, "\x00", ""))
		buf.WriteByte('\n')
	}
	if err := os.WriteFile(file, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	matched := 0
	for _, term := range terms {
		out, err := exec.Command(grep, "-inaE", "-e", term.Pattern, file).Output()
		if err != nil && len(out) > 0 {
			t.Fatalf("grep for denylist line %d: %v", term.Line, err)
		}
		want := map[int]bool{}
		sc := bufio.NewScanner(bytes.NewReader(out))
		sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
		for sc.Scan() {
			n, _, _ := strings.Cut(sc.Text(), ":")
			v, err := strconv.Atoi(n)
			if err != nil {
				t.Fatalf("grep output %q", sc.Text())
			}
			want[v] = true
		}
		diffs := 0
		for i, l := range lines {
			got := term.Match(strings.ReplaceAll(l, "\x00", ""))
			if got != want[i+1] {
				diffs++
				if diffs <= 3 {
					// don't print the line or the term: this test runs in public CI logs
					t.Errorf("denylist line %d: corpus line %d: Go says %v, grep says %v", term.Line, i+1, got, want[i+1])
				}
			}
			if got {
				matched++
			}
		}
	}
	if matched == 0 {
		t.Errorf("no term matched anything in %d lines; the comparison proves nothing", len(lines))
	}
	t.Logf("%d terms agree with grep -iE over %d lines (%d matches)", len(terms), len(lines), matched)
}
