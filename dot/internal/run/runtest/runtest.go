// Package runtest has test helpers for dots' commands: a fake home folder
// and throwaway git repos. Tests only; never touches the real $HOME.
package runtest

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// FakeHome points HOME, the XDG folders and DOTS_CONFIG at a temp dir and
// returns the home path (symlinks resolved).
func FakeHome(t *testing.T) string {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	Must(t, os.MkdirAll(home, 0o755))
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("DOTS_CONFIG", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
	return home
}

// Must fails the test on err.
func Must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Write creates a file and its parents.
func Write(t *testing.T, p, s string) {
	t.Helper()
	Must(t, os.MkdirAll(filepath.Dir(p), 0o755))
	Must(t, os.WriteFile(p, []byte(s), 0o644))
}

// Git runs git in dir and returns its trimmed output.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

// Remote is a bare repo standing in for the remote, with a work tree used
// to push new commits to it.
type Remote struct {
	Bare string // the bare repo (clone from this)
	work string
}

// NewRemote makes a bare repo with one commit on main, in a temp dir.
func NewRemote(t *testing.T) *Remote {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	r := &Remote{Bare: filepath.Join(dir, "remote.git"), work: filepath.Join(dir, "work")}
	Git(t, dir, "init", "--quiet", "--bare", "-b", "main", r.Bare)
	Git(t, dir, "clone", "--quiet", r.Bare, r.work)
	Git(t, r.work, "checkout", "--quiet", "-b", "main")
	r.Commit(t, "README", "hello\n")
	return r
}

// Commit adds a commit changing file and pushes it to the remote.
func (r *Remote) Commit(t *testing.T, file, content string) {
	t.Helper()
	Write(t, filepath.Join(r.work, file), content)
	Git(t, r.work, "add", "-A")
	Git(t, r.work, "commit", "--quiet", "-m", "change "+file)
	Git(t, r.work, "push", "--quiet", "origin", "main")
}

// CommitTree copies the folder src (files keep their mode) to dst in the
// work tree and pushes it as one commit.
func (r *Remote) CommitTree(t *testing.T, src, dst string) {
	t.Helper()
	Must(t, filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		to := filepath.Join(r.work, dst, rel)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			return err
		}
		return os.WriteFile(to, data, info.Mode().Perm())
	}))
	Git(t, r.work, "add", "-A")
	Git(t, r.work, "commit", "--quiet", "-m", "add "+dst)
	Git(t, r.work, "push", "--quiet", "origin", "main")
}

// Clone clones the remote to dir.
func (r *Remote) Clone(t *testing.T, dir string) {
	t.Helper()
	Git(t, filepath.Dir(dir), "clone", "--quiet", r.Bare, dir)
}
