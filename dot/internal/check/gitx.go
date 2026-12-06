package check

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// git runs git in dir and returns stdout. Errors carry git's stderr.
func git(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.quotePath=false"}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return out, nil
}

// splitNUL splits NUL-terminated output.
func splitNUL(b []byte) []string {
	var out []string
	for _, s := range strings.Split(string(b), "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Toplevel is the git toplevel of dir, symlinks resolved.
func Toplevel(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	return resolve(strings.TrimSpace(string(out))), nil
}

// commonDir is the repo's shared git dir (the main clone's .git for a
// worktree), symlinks resolved.
func commonDir(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return resolve(strings.TrimSpace(string(out))), nil
}

// resolve makes p absolute with symlinks resolved, or returns it cleaned if
// it doesn't exist.
func resolve(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// line is one line of a file, numbered from 1.
type line struct {
	n    int
	text string
}

// changedFile is a file the check looks at.
type changedFile struct {
	path  string // relative to the repo root, slash separated
	added bool   // the path itself is new (added, copied, renamed)
	lines []line // added lines (all lines in whole-file modes)
	// binary: git still called the change binary, so lines holds the whole
	// file at the checked revision rather than only the added lines
	binary bool
}

// changeSet is what a check run looks at: the changed files, plus how to read
// any file and list the whole tree at the checked revision.
type changeSet struct {
	mode      string // staged, range, all, files
	root      string // repo toplevel
	rev       string // range mode: the revision checked (B of A..B)
	rangeSpec string // range mode: A..B as given
	files     []*changedFile
}

// content returns a file's content at the checked revision.
func (cs *changeSet) content(p string) ([]byte, error) {
	switch cs.mode {
	case "staged":
		return git(cs.root, "cat-file", "blob", ":"+p)
	case "range":
		return git(cs.root, "cat-file", "blob", cs.rev+":"+p)
	}
	return os.ReadFile(filepath.Join(cs.root, filepath.FromSlash(p)))
}

// tree lists every file in the repo at the checked revision.
func (cs *changeSet) tree() ([]string, error) {
	switch cs.mode {
	case "staged":
		out, err := git(cs.root, "ls-files", "-z")
		return splitNUL(out), err
	case "range":
		out, err := git(cs.root, "ls-tree", "-r", "-z", "--name-only", cs.rev)
		return splitNUL(out), err
	}
	return worktreeFiles(cs.root)
}

// worktreeFiles lists the files in a working tree: tracked plus untracked
// ones git doesn't ignore, minus tracked files deleted from disk. Outside git
// it walks the folder.
func worktreeFiles(root string) ([]string, error) {
	out, err := git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return walkFiles(root)
	}
	seen := map[string]bool{}
	var files []string
	for _, p := range splitNUL(out) {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p))); err == nil {
			files = append(files, p)
		}
	}
	return files, nil
}

func walkFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	return files, err
}

// rangeRev is the revision a range checks: B of A..B or A...B, HEAD if empty.
func rangeRev(r string) string {
	rev := r
	if i := strings.LastIndex(r, ".."); i >= 0 {
		rev = strings.TrimPrefix(r[i+2:], ".")
	}
	if rev == "" {
		rev = "HEAD"
	}
	return rev
}

// diffConfig neutralizes git settings that could hide content from the diff:
// a global attributes file (core.attributesFile) that marks files -diff or
// binary, and prefix settings the parser doesn't expect. Attributes from the
// repo's .gitattributes and .git/info/attributes can't be switched off with
// config, so diffArgs also passes --text and --no-textconv; any file git still
// reports as binary is read whole (see diffChanges).
var diffConfig = []string{
	"-c", "core.attributesFile=" + os.DevNull,
	"-c", "diff.noprefix=false",
	"-c", "diff.mnemonicPrefix=false",
	"-c", "diff.relative=false",
}

// diffArgs are the diff options every change-set diff uses: content is
// always shown as text, never through an external diff or a textconv filter.
var diffArgs = []string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--text", "--find-renames"}

// diffChanges builds the change set for staged mode (rng == "") or a range.
func diffChanges(root, rng string) (*changeSet, error) {
	cs := &changeSet{mode: "staged", root: root}
	which := []string{"--cached"}
	if rng != "" {
		cs.mode, cs.rev, cs.rangeSpec = "range", rangeRev(rng), rng
		which = []string{rng}
	}
	common := append(append([]string{}, diffConfig...), diffArgs...)

	// status first: the authoritative list of changed paths
	args := append(append(append([]string{}, common...), "--name-status", "-z", "--diff-filter=ACMRT"), which...)
	out, err := git(root, args...)
	if err != nil {
		return nil, err
	}
	byPath := map[string]*changedFile{}
	fields := splitNUL(out)
	for i := 0; i < len(fields); i++ {
		status := fields[i]
		if status == "" {
			continue
		}
		f := &changedFile{}
		switch status[0] {
		case 'R', 'C':
			if i+2 >= len(fields) {
				return nil, fmt.Errorf("unexpected git diff --name-status output")
			}
			f.path, f.added = fields[i+2], true
			i += 2
		default:
			if i+1 >= len(fields) {
				return nil, fmt.Errorf("unexpected git diff --name-status output")
			}
			f.path, f.added = fields[i+1], status[0] == 'A'
			i++
		}
		cs.files = append(cs.files, f)
		byPath[f.path] = f
	}

	// then the added lines
	args = append(append(append([]string{}, common...), "--unified=0", "--src-prefix=a/", "--dst-prefix=b/", "--diff-filter=ACMRT"), which...)
	out, err = git(root, args...)
	if err != nil {
		return nil, err
	}
	if err := parseDiff(out, byPath); err != nil {
		return nil, err
	}

	if err := cs.readBinary(); err != nil {
		return nil, err
	}
	return cs, nil
}

// readBinary fills in the lines of files git still showed as binary despite
// --text: the whole file at the checked revision, so nothing is skipped.
// Content that can't be read fails the run rather than passing unchecked.
func (cs *changeSet) readBinary() error {
	for _, f := range cs.files {
		if !f.binary {
			continue
		}
		data, err := cs.content(f.path)
		if err != nil {
			return fmt.Errorf("%s: git shows it as binary and its content can't be read for the check: %v", f.path, err)
		}
		f.lines = splitLines(data)
	}
	return nil
}

// parseDiff fills in added lines (numbered in the new file) from unified diff
// output, for the files in byPath.
func parseDiff(out []byte, byPath map[string]*changedFile) error {
	var cur *changedFile
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	inHunk := false
	for sc.Scan() {
		l := sc.Text()
		switch {
		case strings.HasPrefix(l, "diff --git "):
			cur, inHunk = nil, false
		case !inHunk && strings.HasPrefix(l, "+++ "):
			p := strings.TrimSuffix(l[4:], "\t")
			if strings.HasPrefix(p, `"`) {
				if uq, err := strconv.Unquote(p); err == nil {
					p = uq
				}
			}
			cur = byPath[strings.TrimPrefix(p, "b/")]
		case !inHunk && strings.HasPrefix(l, "Binary files "):
			for p, f := range byPath {
				if strings.HasSuffix(l, " b/"+p+" differ") {
					f.binary = true
				}
			}
		case strings.HasPrefix(l, "@@ "):
			inHunk = true
			// @@ -a[,b] +c[,d] @@
			plus := strings.Index(l, " +")
			if plus < 0 {
				return fmt.Errorf("bad hunk header %q", l)
			}
			spec := l[plus+2:]
			if sp := strings.IndexByte(spec, ' '); sp >= 0 {
				spec = spec[:sp]
			}
			start, _, _ := strings.Cut(spec, ",")
			v, err := strconv.Atoi(start)
			if err != nil {
				return fmt.Errorf("bad hunk header %q", l)
			}
			n = v
		case inHunk && strings.HasPrefix(l, "+"):
			if cur != nil {
				cur.lines = append(cur.lines, line{n: n, text: l[1:]})
			}
			n++
		case inHunk && strings.HasPrefix(l, " "):
			n++
		}
	}
	return sc.Err()
}

// wholeFiles builds a change set treating every line of the given files (in
// the working tree) as added. Missing files are skipped.
func wholeFiles(root, mode string, paths []string) (*changeSet, error) {
	cs := &changeSet{mode: mode, root: root}
	for _, p := range paths {
		full := filepath.Join(root, filepath.FromSlash(p))
		fi, err := os.Lstat(full)
		if err != nil {
			continue
		}
		f := &changedFile{path: p, added: true}
		cs.files = append(cs.files, f)
		if !fi.Mode().IsRegular() {
			continue // symlinks and the like: only the path is checked
		}
		data, err := os.ReadFile(full)
		if err != nil {
			return nil, err
		}
		// binary content is checked too: a NUL byte must not hide a term
		f.binary = isBinary(data)
		f.lines = splitLines(data)
	}
	return cs, nil
}

func isBinary(data []byte) bool {
	head := data
	if len(head) > 8000 {
		head = head[:8000]
	}
	return bytes.IndexByte(head, 0) >= 0
}

func splitLines(data []byte) []line {
	s := strings.TrimSuffix(string(data), "\n")
	if s == "" {
		return nil
	}
	parts := strings.Split(s, "\n")
	lines := make([]line, len(parts))
	for i, p := range parts {
		lines[i] = line{n: i + 1, text: strings.TrimSuffix(p, "\r")}
	}
	return lines
}
