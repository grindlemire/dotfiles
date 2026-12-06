package check

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

// tmplResult is the outcome for one template.
type tmplResult struct {
	File   string
	Err    string // empty when it rendered or parsed
	How    string // "chezmoi" or "parse"
	Reason string // why it was only parsed
}

// tmplChecker renders templates with chezmoi when it is available, against
// a copy of the source state at the checked revision, and otherwise parses
// them with text/template.
type tmplChecker struct {
	chezmoi string // chezmoi binary, "" when not on PATH
	cs      *changeSet
	tmp     string

	src     string // source root (home/) at the checked revision
	home    string // fake HOME
	cfg     string // chezmoi config rendered from .chezmoi.<fmt>.tmpl
	cfgErr  *tmplResult
	setup   bool
	setupEr error
}

// externalFuncs call out to password managers, the network or other
// programs: templates using them are only parsed, never rendered, so a
// commit never prompts for Touch ID or runs a command.
var externalFuncs = regexp.MustCompile(`(?:^|[^.$\w])(onepassword\w*|bitwarden\w*|keepassxc\w*|lastpass\w*|pass|passFields|passRaw|passhole|gopass\w*|vault|keyring|secret|secretJSON|awsSecretsManager\w*|azureKeyVault|doppler\w*|ejsonDecrypt\w*|hcpVaultSecret\w*|dashlane\w*|keeper\w*|rbw\w*|protonPass\w*|output|outputList|exec|gitHub\w*|decrypt|encrypt|ioreg)\b`)

var delimDirective = regexp.MustCompile(`chezmoi:template:(.*)`)
var delimDirectiveLine = regexp.MustCompile(`(?m)^.*chezmoi:template:.*$\n?`)
var delimKV = regexp.MustCompile(`(left|right)-delimiter=("[^"]*"|'[^']*'|\S+)`)

// delims reads chezmoi's template directive for custom delimiters.
func delims(content string) (string, string) {
	left, right := "{{", "}}"
	for _, m := range delimDirective.FindAllStringSubmatch(content, -1) {
		for _, kv := range delimKV.FindAllStringSubmatch(m[1], -1) {
			v := strings.Trim(kv[2], `"'`)
			if kv[1] == "left" {
				left = v
			} else {
				right = v
			}
		}
	}
	return left, right
}

// actions returns the text inside template delimiters.
func actions(content, left, right string) string {
	var b strings.Builder
	for {
		i := strings.Index(content, left)
		if i < 0 {
			return b.String()
		}
		content = content[i+len(left):]
		j := strings.Index(content, right)
		if j < 0 {
			b.WriteString(content)
			return b.String()
		}
		b.WriteString(content[:j])
		b.WriteByte('\n')
		content = content[j+len(right):]
	}
}

var commentsAndStrings = regexp.MustCompile("(?s)/\\*.*?\\*/|\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`")

// stripCommentsAndStrings drops template comments and string literals from
// action text, so only code is searched for function names.
func stripCommentsAndStrings(s string) string {
	return commentsAndStrings.ReplaceAllString(s, " ")
}

// parseTemplate parses content with text/template and stub functions.
func parseTemplate(name, content string) error {
	left, right := delims(content)
	// chezmoi drops directive lines before parsing
	content = delimDirectiveLine.ReplaceAllString(content, "")
	_, err := template.New(name).Delims(left, right).Funcs(stubFuncs).Option("missingkey=zero").Parse(content)
	return err
}

// check checks one template file (path relative to the repo root).
func (tc *tmplChecker) check(p string, e Entry) tmplResult {
	data, err := tc.cs.content(p)
	if err != nil {
		return tmplResult{File: p, Err: err.Error(), How: "parse"}
	}
	content := string(data)
	parse := func(reason string) tmplResult {
		r := tmplResult{File: p, How: "parse", Reason: reason}
		if err := parseTemplate(p, content); err != nil {
			r.Err = err.Error()
		}
		return r
	}
	if tc.chezmoi == "" {
		return parse("chezmoi isn't on PATH")
	}
	if strings.HasPrefix(e.Source, ".chezmoitemplates/") {
		return parse("a partial in .chezmoitemplates/ (rendered through the files that include it)")
	}
	left, right := delims(content)
	if m := externalFuncs.FindStringSubmatch(stripCommentsAndStrings(actions(content, left, right))); m != nil {
		return parse(fmt.Sprintf("calls %s, which reaches outside the machine or runs a program", m[1]))
	}
	// a template that doesn't even parse needs no chezmoi run
	if err := parseTemplate(p, content); err != nil && !strings.Contains(err.Error(), "function") {
		return tmplResult{File: p, How: "parse", Err: err.Error()}
	}
	if err := tc.prepare(); err != nil {
		return parse("couldn't prepare a chezmoi source copy: " + err.Error())
	}
	rel, _ := underRoot(p)
	if isConfigTemplate(e.Source) {
		if tc.cfgErr != nil {
			return *tc.cfgErr
		}
		return tmplResult{File: p, How: "chezmoi"}
	}
	out, err := tc.run(tc.cfg, "execute-template", "--file", filepath.Join(tc.src, filepath.FromSlash(rel)))
	r := tmplResult{File: p, How: "chezmoi"}
	if err != nil {
		r.Err = firstLines(out, err)
	}
	return r
}

func isConfigTemplate(src string) bool {
	known, _, _ := specialFile(src)
	return known && strings.HasPrefix(src, ".chezmoi.") && !strings.Contains(src, "/")
}

func firstLines(out []byte, err error) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return err.Error()
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 5 {
		lines = append(lines[:5], "...")
	}
	return strings.Join(lines, "\n")
}

// run runs chezmoi against the source copy with a fake HOME.
func (tc *tmplChecker) run(cfg string, args ...string) ([]byte, error) {
	full := append([]string{
		"--source", tc.src, "--config", cfg, "--destination", tc.home,
		"--persistent-state", filepath.Join(tc.tmp, "chezmoistate.boltdb"),
		"--cache", filepath.Join(tc.tmp, "cache"), "--color", "false", "--no-pager",
	}, args...)
	cmd := exec.Command(tc.chezmoi, full...)
	cmd.Env = append(os.Environ(),
		"HOME="+tc.home,
		"XDG_CONFIG_HOME="+filepath.Join(tc.home, ".config"),
		"XDG_CACHE_HOME="+filepath.Join(tc.home, ".cache"),
		"XDG_DATA_HOME="+filepath.Join(tc.home, ".local", "share"),
		"XDG_STATE_HOME="+filepath.Join(tc.home, ".local", "state"),
	)
	cmd.Stdin = strings.NewReader("")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		// the error text is what chezmoi printed on stderr
		return stderr.Bytes(), err
	}
	return out, nil
}

// prepare copies the source state at the checked revision (whole-file modes
// use the working tree in place) and renders the config template once.
func (tc *tmplChecker) prepare() error {
	if tc.setup {
		return tc.setupEr
	}
	tc.setup = true
	tc.setupEr = tc.doPrepare()
	return tc.setupEr
}

func (tc *tmplChecker) doPrepare() error {
	tc.home = filepath.Join(tc.tmp, "home")
	if err := os.MkdirAll(tc.home, 0o700); err != nil {
		return err
	}
	switch tc.cs.mode {
	case "staged":
		dst := filepath.Join(tc.tmp, "src")
		out, err := git(tc.cs.root, "ls-files", "-z", "--", SourceRoot)
		if err != nil {
			return err
		}
		if len(out) > 0 {
			cmd := exec.Command("git", "-C", tc.cs.root, "checkout-index", "-z", "--stdin", "--prefix="+dst+"/")
			cmd.Stdin = bytes.NewReader(out)
			if b, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("git checkout-index: %s", strings.TrimSpace(string(b)))
			}
		}
		tc.src = filepath.Join(dst, SourceRoot)
	case "range":
		dst := filepath.Join(tc.tmp, "src")
		out, err := git(tc.cs.root, "archive", "--format=tar", tc.cs.rev, "--", SourceRoot)
		if err != nil && !strings.Contains(err.Error(), "did not match") {
			return err
		}
		if err := untar(out, dst); err != nil {
			return err
		}
		tc.src = filepath.Join(dst, SourceRoot)
	default:
		tc.src = filepath.Join(tc.cs.root, SourceRoot)
	}
	if err := os.MkdirAll(tc.src, 0o755); err != nil {
		return err
	}

	// render the config template, if there is one, like `chezmoi init` would
	tc.cfg = filepath.Join(tc.tmp, "empty.toml")
	if err := os.WriteFile(tc.cfg, nil, 0o600); err != nil {
		return err
	}
	for _, f := range []string{"toml", "yaml", "json", "jsonc"} {
		name := ".chezmoi." + f + ".tmpl"
		file := filepath.Join(tc.src, name)
		if _, err := os.Stat(file); err != nil {
			continue
		}
		out, err := tc.run(tc.cfg, "execute-template", "--init",
			"--promptBool", "gui=false", "--promptString", "profile=full", "--promptString", "signing_key=",
			"--file", file)
		if err != nil {
			tc.cfgErr = &tmplResult{File: SourceRoot + "/" + name, How: "chezmoi", Err: firstLines(out, err)}
			break
		}
		cfg := filepath.Join(tc.tmp, "chezmoi."+f)
		if err := os.WriteFile(cfg, out, 0o600); err != nil {
			return err
		}
		tc.cfg = cfg
		break
	}
	return nil
}

// untar extracts regular files and directories from a tar stream into dst.
func untar(data []byte, dst string) error {
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := path.Clean(h.Name)
		if strings.HasPrefix(name, "../") || name == ".." || path.IsAbs(name) {
			continue
		}
		target := filepath.Join(dst, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, os.FileMode(h.Mode)&0o755|0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, tr)
			f.Close()
			if err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(h.Linkname, target); err != nil {
				return err
			}
		}
	}
}
