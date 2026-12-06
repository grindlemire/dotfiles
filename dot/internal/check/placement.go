package check

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SourceRoot is the folder in each repo that holds the chezmoi source state
// (both repos' .chezmoiroot say "home").
const SourceRoot = "home"

// Top-level paths allowed outside home/, from CONTRACT.md. An entry matches
// the path itself and anything below it.
var (
	publicAllowed = []string{
		SourceRoot, "dot", "skills", "writing", "scripts", "hooks", "docs", ".github",
		"completions", "test", "vscode", "zed",
		"AGENTS.md", "README.md", ".chezmoiroot", ".gitignore", ".goreleaser.yaml",
		// legacy, until migration
		"zshrc.sh", "zprofile.sh", "macbook.sh", "docker.sh", "virtualenv.sh",
		"worktree.sh", "bootstrap.sh", "mise/config.toml", "ghostty/config",
		"claude/statusline.sh",
	}
	privateAllowed = []string{
		SourceRoot, "profiles", "docs",
		"denylist", "repos.conf", "dot.toml", "AGENTS.md", "README.md", ".chezmoiroot",
		// legacy files are listed in the private repo's dot.toml ([check]
		// allow), so this public program never names them
	}
)

func allowedPath(p string, allowed []string) bool {
	for _, a := range allowed {
		a = strings.TrimSuffix(a, "/")
		if p == a || strings.HasPrefix(p, a+"/") {
			return true
		}
	}
	return false
}

// extraAllowed reads `allow = [...]` from the [check] table of the private
// repo's dot.toml: legacy paths whose names the public program must not spell
// out. A missing file or table means none.
func extraAllowed(root string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(root, "dot.toml"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseCheckAllow(data)
}

// parseCheckAllow is a minimal TOML reader for one key: [check] allow, an
// array of strings that may span lines.
func parseCheckAllow(data []byte) ([]string, error) {
	var out []string
	inCheck, inArray := false, false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		l := strings.TrimSpace(stripTOMLComment(sc.Text()))
		if l == "" {
			continue
		}
		if !inArray && strings.HasPrefix(l, "[") {
			inCheck = l == "[check]"
			continue
		}
		if !inCheck {
			continue
		}
		if !inArray {
			k, v, ok := strings.Cut(l, "=")
			if !ok || strings.TrimSpace(k) != "allow" {
				continue
			}
			v = strings.TrimSpace(v)
			if !strings.HasPrefix(v, "[") {
				return nil, fmt.Errorf("dot.toml: [check] allow must be an array of strings")
			}
			l, inArray = v[1:], true
		}
		closed := false
		if i := strings.LastIndex(l, "]"); i >= 0 && !strings.Contains(l[i:], `"`) {
			l, closed = l[:i], true
		}
		for _, item := range strings.Split(l, ",") {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			s, err := strconv.Unquote(item)
			if err != nil {
				if len(item) >= 2 && item[0] == '\'' && item[len(item)-1] == '\'' {
					s = item[1 : len(item)-1]
				} else {
					return nil, fmt.Errorf("dot.toml: [check] allow: bad item %s", item)
				}
			}
			out = append(out, s)
		}
		if closed {
			inArray = false
		}
	}
	return out, sc.Err()
}

func stripTOMLComment(l string) string {
	inStr := byte(0)
	for i := 0; i < len(l); i++ {
		c := l[i]
		switch {
		case inStr != 0 && c == '\\' && inStr == '"':
			i++
		case inStr != 0 && c == inStr:
			inStr = 0
		case inStr == 0 && (c == '"' || c == '\''):
			inStr = c
		case inStr == 0 && c == '#':
			return l[:i]
		}
	}
	return l
}

// placementProblem is one finding of the placement check.
type placementProblem struct {
	File string
	Msg  string
}

// namesCheck checks the changed paths: inside home/ they must be valid
// chezmoi source names; outside, they must sit in an allowed place.
func namesCheck(files []*changedFile, allowed []string) []placementProblem {
	var probs []placementProblem
	for _, f := range files {
		rel, ok := underRoot(f.path)
		if !ok {
			if !allowedPath(f.path, allowed) {
				probs = append(probs, placementProblem{f.path, "not an allowed place outside home/ (see CONTRACT.md, Leak check and placement)"})
			}
			continue
		}
		e := Translate(rel, false)
		for _, p := range e.Problems {
			probs = append(probs, placementProblem{f.path, p})
		}
	}
	return probs
}

// underRoot returns p relative to home/, if it is inside it.
func underRoot(p string) (string, bool) {
	rel, ok := strings.CutPrefix(p, SourceRoot+"/")
	return rel, ok && rel != ""
}

// sourceEntries translates the files under home/ in a repo listing.
func sourceEntries(files []string) []Entry {
	var out []Entry
	for _, f := range files {
		if rel, ok := underRoot(f); ok {
			out = append(out, Translate(rel, false))
		}
	}
	return out
}

// overlapCheck reports targets both sources claim. Two modify_ scripts on
// the same target are allowed: they compose (each sets its own keys). A
// target inside the other source's exact_ directory, or a file where the
// other has a directory, also counts. restrict limits the report to entries
// whose source (relative to home/) is in it; nil reports everything.
func overlapCheck(this, other []Entry, otherName string, restrict map[string]bool) []placementProblem {
	type side struct {
		byTarget map[string]Entry
		dirs     map[string]bool // every directory implied by a target
		exact    map[string]bool
	}
	index := func(es []Entry) side {
		s := side{map[string]Entry{}, map[string]bool{}, map[string]bool{}}
		for _, e := range es {
			for _, x := range e.Exact {
				s.exact[x] = true
			}
			if !e.Kind.HasTarget() || e.Target == "" {
				continue
			}
			s.byTarget[e.Target] = e
			for d := path.Dir(e.Target); d != "." && d != "/"; d = path.Dir(d) {
				s.dirs[d] = true
			}
		}
		return s
	}
	o := index(other)
	t := index(this)
	var probs []placementProblem
	seen := map[string]bool{}
	add := func(e Entry, msg string) {
		key := e.Source + "\x00" + msg
		if seen[key] {
			return
		}
		seen[key] = true
		probs = append(probs, placementProblem{SourceRoot + "/" + e.Source, msg})
	}
	for _, e := range this {
		if restrict != nil && !restrict[e.Source] {
			continue
		}
		if !e.Kind.HasTarget() || e.Target == "" {
			continue
		}
		if oe, ok := o.byTarget[e.Target]; ok && !(e.Kind == KindModify && oe.Kind == KindModify) {
			add(e, fmt.Sprintf("~/%s is also managed by the %s repo (%s/%s)", e.Target, otherName, SourceRoot, oe.Source))
		}
		if o.dirs[e.Target] {
			add(e, fmt.Sprintf("~/%s is a directory in the %s repo", e.Target, otherName))
		}
		for d := path.Dir(e.Target); d != "." && d != "/"; d = path.Dir(d) {
			if oe, ok := o.byTarget[d]; ok {
				add(e, fmt.Sprintf("~/%s is a file in the %s repo (%s/%s)", d, otherName, SourceRoot, oe.Source))
			}
			if o.exact[d] {
				add(e, fmt.Sprintf("~/%s is an exact_ directory in the %s repo: applying it would delete ~/%s", d, otherName, e.Target))
			}
		}
		// this entry's own exact_ directories swallowing the other's targets
		for _, x := range e.Exact {
			for ot := range o.byTarget {
				if strings.HasPrefix(ot, x+"/") && t.byTarget[ot].Source == "" {
					add(e, fmt.Sprintf("~/%s is an exact_ directory here: applying it would delete ~/%s from the %s repo", x, ot, otherName))
				}
			}
		}
	}
	sort.Slice(probs, func(i, j int) bool {
		if probs[i].File != probs[j].File {
			return probs[i].File < probs[j].File
		}
		return probs[i].Msg < probs[j].Msg
	})
	return probs
}

// Targets lists what a repo's working tree manages: the targets (relative to
// $HOME, slash separated) of the files under its home/, translated by name.
// It ignores .chezmoiignore, so it may list targets chezmoi skips here.
func Targets(repoDir string) ([]string, error) {
	files, err := worktreeFiles(repoDir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range sourceEntries(files) {
		if e.Kind.HasTarget() && e.Target != "" {
			out = append(out, e.Target)
		}
	}
	return out, nil
}
