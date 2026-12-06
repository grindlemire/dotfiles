package run

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Git runs a read-only git command in dir and returns its trimmed output.
func Git(dir string, args ...string) (string, error) {
	return Runner{Dir: dir}.Output("git", args...)
}

// IsRepo reports whether dir is the top of a git clone (or worktree).
func IsRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// CurrentBranch is the checked-out branch, or "" when HEAD is detached.
func CurrentBranch(dir string) string {
	b, err := Git(dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return b
}

// DefaultBranch is the remote's default branch: origin/HEAD if known, else
// the first of main and master that exists on the current branch's remote,
// else the current branch's upstream branch name.
func DefaultBranch(dir string) string {
	remote := "origin"
	if b := CurrentBranch(dir); b != "" {
		if r, err := Git(dir, "config", "branch."+b+".remote"); err == nil && r != "" && r != "." {
			remote = r
		}
	}
	if ref, err := Git(dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/"+remote+"/HEAD"); err == nil {
		return strings.TrimPrefix(ref, remote+"/")
	}
	for _, b := range []string{"main", "master"} {
		if _, err := Git(dir, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+b); err == nil {
			return b
		}
	}
	if up, err := Git(dir, "rev-parse", "--abbrev-ref", "@{u}"); err == nil {
		return strings.TrimPrefix(up, remote+"/")
	}
	return ""
}

// Dirty returns `git status --short` (empty when the tree is clean).
func Dirty(dir string) (string, error) {
	return Git(dir, "status", "--short")
}

// DirtyTracked is Dirty without untracked files: what stops a fast-forward.
// (git merge --ff-only itself refuses to overwrite an untracked file.)
func DirtyTracked(dir string) (string, error) {
	return Git(dir, "status", "--short", "--untracked-files=no")
}

// Behind counts commits in the upstream that HEAD doesn't have, from local
// refs only. ok is false when there is no upstream.
func Behind(dir string) (n int, ok bool) {
	if same, known := UpToDateFast(dir); known && same {
		return 0, true
	}
	out, err := Git(dir, "rev-list", "--count", "HEAD..@{u}")
	if err != nil {
		return 0, false
	}
	n, err = strconv.Atoi(out)
	return n, err == nil
}
