// Package fsx is dots' safe linking: it replaces something in $HOME only when
// dots (or the old install scripts) put it there. See "Safe apply" in
// ../../CONTRACT.md.
package fsx

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Repos is the set of repo clones a link may point into and still count as
// dots'. Each clone is known by its configured path and its real path, so
// ~/dotfiles -> ~/code/personal/dotfiles matches links written either way.
type Repos struct {
	roots []string
}

// NewRepos builds the set from clone paths (missing clones are fine).
func NewRepos(dirs ...string) Repos {
	var r Repos
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		r.roots = append(r.roots, p)
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		d = filepath.Clean(d)
		add(d)
		if real, err := filepath.EvalSymlinks(d); err == nil {
			add(real)
		}
	}
	return r
}

// Contains reports whether path is one of the clones or inside one, comparing
// the path as written and with symlinks resolved.
func (r Repos) Contains(path string) bool {
	if r.containsLexical(path) {
		return true
	}
	if real, err := filepath.EvalSymlinks(path); err == nil && r.containsLexical(real) {
		return true
	}
	// The path may not exist (a link to a file since removed from the repo):
	// resolve its nearest existing parent instead.
	dir, rest := filepath.Dir(path), filepath.Base(path)
	for dir != filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return r.containsLexical(filepath.Join(real, rest))
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = filepath.Dir(dir)
	}
	return false
}

// IsClone reports whether path is itself one of the clones, as configured or
// resolved (such as ~/dotfiles when it links to ~/code/personal/dotfiles).
func (r Repos) IsClone(path string) bool {
	path = filepath.Clean(path)
	for _, root := range r.roots {
		if path == root {
			return true
		}
	}
	return false
}

func (r Repos) containsLexical(p string) bool {
	p = filepath.Clean(p)
	for _, root := range r.roots {
		if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// State says what is at a path, for the safe-apply rule.
type State int

const (
	Missing     State = iota // nothing there
	BrokenLink               // a symlink whose destination doesn't exist
	RepoLink                 // a symlink pointing into a repo clone
	ForeignLink              // a symlink pointing somewhere else that exists
	Dir                      // a real folder
	File                     // a real file (or other non-link entry)
)

func (s State) String() string {
	return [...]string{"missing", "broken link", "link into a repo", "link", "folder", "file"}[s]
}

// LinkDest returns a symlink's destination as an absolute path.
func LinkDest(path string) (string, error) {
	dest, err := os.Readlink(path)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(dest) {
		dest = filepath.Join(filepath.Dir(path), dest)
	}
	return filepath.Clean(dest), nil
}

// Inspect says what is at path.
func (r Repos) Inspect(path string) (State, error) {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return Missing, nil
	}
	if err != nil {
		return 0, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		dest, err := LinkDest(path)
		if err != nil {
			return 0, err
		}
		if r.Contains(dest) {
			if _, err := os.Stat(path); err != nil {
				return BrokenLink, nil
			}
			return RepoLink, nil
		}
		if _, err := os.Stat(path); err != nil {
			return BrokenLink, nil
		}
		return ForeignLink, nil
	}
	if fi.IsDir() {
		return Dir, nil
	}
	return File, nil
}

// Replaceable reports whether dots may replace what is at path: nothing there,
// a broken link, or a link into a repo clone.
func (r Repos) Replaceable(path string) bool {
	s, err := r.Inspect(path)
	return err == nil && (s == Missing || s == BrokenLink || s == RepoLink)
}

// UnderRepoLink reports whether one of path's parent folders, up to (not
// including) stop, is a symlink into a repo clone. Anything seen through such
// a link is repo content, not the user's, so it is safe to replace once the
// parent link is replaced.
func (r Repos) UnderRepoLink(path, stop string) bool {
	stop = filepath.Clean(stop)
	for dir := filepath.Dir(path); dir != stop && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if s, err := r.Inspect(dir); err == nil && s == RepoLink {
			return true
		}
	}
	return false
}

// Result is what Link did.
type Result int

const (
	Unchanged Result = iota // already linked to src
	Linked                  // created or replaced the link (or would, under dry-run)
	Skipped                 // something else is there: left alone
)

// Link makes dst a symlink to src if that is safe: dst is missing, a broken
// link, or a link into a repo clone. Anything else is left alone and reported
// as Skipped. Parent folders are created as needed. Under dryRun nothing
// changes; the result says what would happen.
func (r Repos) Link(src, dst string, dryRun bool) (Result, error) {
	if dest, err := LinkDest(dst); err == nil && sameFile(dest, src) {
		return Unchanged, nil
	}
	state, err := r.Inspect(dst)
	if err != nil {
		return Skipped, err
	}
	switch state {
	case Missing, BrokenLink, RepoLink:
	default:
		return Skipped, nil
	}
	// A parent folder that is a real file blocks the link.
	if parent, ok := blockingParent(filepath.Dir(dst)); !ok {
		return Skipped, fmt.Errorf("%s is not a folder", parent)
	}
	if dryRun {
		return Linked, nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return Skipped, err
	}
	if state != Missing {
		// Only ever a symlink here (broken or into a repo): removing it
		// removes the link, never what it points to.
		if err := os.Remove(dst); err != nil {
			return Skipped, err
		}
	}
	if err := os.Symlink(src, dst); err != nil {
		return Skipped, err
	}
	return Linked, nil
}

// blockingParent walks up from dir and reports the first existing ancestor
// that isn't a folder.
func blockingParent(dir string) (string, bool) {
	for d := dir; d != filepath.Dir(d); d = filepath.Dir(d) {
		fi, err := os.Stat(d)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !fi.IsDir() {
			return d, false
		}
		return "", true
	}
	return "", true
}

func sameFile(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}
