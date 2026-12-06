package fsx

import (
	"os"
	"path/filepath"
	"testing"
)

// layout: <tmp>/code/dots is the real clone; <tmp>/home/dotfiles links to it.
func setup(t *testing.T) (home, real, clone string) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real = filepath.Join(tmp, "code", "dots")
	home = filepath.Join(tmp, "home")
	clone = filepath.Join(home, "dotfiles")
	must(t, os.MkdirAll(filepath.Join(real, "home"), 0o755))
	must(t, os.MkdirAll(home, 0o755))
	must(t, os.Symlink(real, clone))
	write(t, filepath.Join(real, "home", "dot_zshrc"), "zsh\n")
	write(t, filepath.Join(real, "zshrc.sh"), "legacy\n")
	return home, real, clone
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t *testing.T, p, s string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(p), 0o755))
	must(t, os.WriteFile(p, []byte(s), 0o644))
}

func TestInspect(t *testing.T) {
	home, real, clone := setup(t)
	r := NewRepos(clone, filepath.Join(home, "dotfiles-private"))
	elsewhere := filepath.Join(home, "elsewhere")
	write(t, elsewhere, "x")

	cases := map[string]struct {
		make func(p string)
		want State
	}{
		"missing":                 {func(string) {}, Missing},
		"file":                    {func(p string) { write(t, p, "mine") }, File},
		"dir":                     {func(p string) { must(t, os.Mkdir(p, 0o755)) }, Dir},
		"broken":                  {func(p string) { must(t, os.Symlink(filepath.Join(home, "nope"), p)) }, BrokenLink},
		"foreign":                 {func(p string) { must(t, os.Symlink(elsewhere, p)) }, ForeignLink},
		"via configured path":     {func(p string) { must(t, os.Symlink(filepath.Join(clone, "zshrc.sh"), p)) }, RepoLink},
		"via real path":           {func(p string) { must(t, os.Symlink(filepath.Join(real, "zshrc.sh"), p)) }, RepoLink},
		"relative into repo":      {func(p string) { must(t, os.Symlink("dotfiles/zshrc.sh", p)) }, RepoLink},
		"into repo, file removed": {func(p string) { must(t, os.Symlink(filepath.Join(clone, "gone.sh"), p)) }, BrokenLink},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(home, "."+name)
			c.make(p)
			got, err := r.Inspect(p)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("Inspect = %v, want %v", got, c.want)
			}
		})
	}
}

func TestContainsResolvesSymlinkedClone(t *testing.T) {
	home, real, clone := setup(t)
	// Configured as the real path, link written through the symlink.
	r := NewRepos(real)
	if !r.Contains(filepath.Join(clone, "zshrc.sh")) {
		t.Error("link through ~/dotfiles not recognized when the config names the real path")
	}
	if !r.Contains(filepath.Join(clone, "missing", "file")) {
		t.Error("missing file inside the clone not recognized")
	}
	if r.Contains(filepath.Join(home, "dotfiles-other", "x")) {
		t.Error("sibling folder with a shared prefix counted as inside the clone")
	}
}

func TestLink(t *testing.T) {
	home, real, clone := setup(t)
	r := NewRepos(clone)
	src := filepath.Join(clone, "home", "dot_zshrc")

	t.Run("creates with parents", func(t *testing.T) {
		dst := filepath.Join(home, ".config", "zsh", "a.zsh")
		res, err := r.Link(src, dst, false)
		if err != nil || res != Linked {
			t.Fatalf("Link = %v, %v", res, err)
		}
		if d, _ := os.Readlink(dst); d != src {
			t.Errorf("link points at %q", d)
		}
		// Again: unchanged.
		if res, err := r.Link(src, dst, false); err != nil || res != Unchanged {
			t.Errorf("second Link = %v, %v", res, err)
		}
		// Same file through the real path counts as unchanged too.
		if res, _ := r.Link(filepath.Join(real, "home", "dot_zshrc"), dst, false); res != Unchanged {
			t.Errorf("Link via real path = %v, want Unchanged", res)
		}
	})

	t.Run("replaces legacy link", func(t *testing.T) {
		dst := filepath.Join(home, ".zshrc")
		must(t, os.Symlink(filepath.Join(clone, "zshrc.sh"), dst))
		if res, err := r.Link(src, dst, false); err != nil || res != Linked {
			t.Fatalf("Link = %v, %v", res, err)
		}
		if d, _ := os.Readlink(dst); d != src {
			t.Errorf("link points at %q", d)
		}
		if _, err := os.Stat(filepath.Join(real, "zshrc.sh")); err != nil {
			t.Error("replacing the link removed the repo file it pointed to")
		}
	})

	t.Run("skips real file", func(t *testing.T) {
		dst := filepath.Join(home, ".bashrc")
		write(t, dst, "mine")
		if res, err := r.Link(src, dst, false); err != nil || res != Skipped {
			t.Fatalf("Link = %v, %v", res, err)
		}
		if b, _ := os.ReadFile(dst); string(b) != "mine" {
			t.Error("real file changed")
		}
	})

	t.Run("skips foreign link", func(t *testing.T) {
		other := filepath.Join(home, "other")
		write(t, other, "x")
		dst := filepath.Join(home, ".foreign")
		must(t, os.Symlink(other, dst))
		if res, _ := r.Link(src, dst, false); res != Skipped {
			t.Fatalf("Link = %v", res)
		}
	})

	t.Run("dry run changes nothing", func(t *testing.T) {
		dst := filepath.Join(home, ".dry", "x")
		if res, err := r.Link(src, dst, true); err != nil || res != Linked {
			t.Fatalf("Link = %v, %v", res, err)
		}
		if _, err := os.Lstat(filepath.Dir(dst)); !os.IsNotExist(err) {
			t.Error("dry run created something")
		}
	})

	t.Run("file in the way of the parent", func(t *testing.T) {
		write(t, filepath.Join(home, ".blocker"), "x")
		res, err := r.Link(src, filepath.Join(home, ".blocker", "x"), false)
		if err == nil || res != Skipped {
			t.Fatalf("Link = %v, %v; want a skip with an error", res, err)
		}
	})
}

func TestUnderRepoLink(t *testing.T) {
	home, real, clone := setup(t)
	must(t, os.MkdirAll(filepath.Join(real, "zsh"), 0o755))
	write(t, filepath.Join(real, "zsh", "a.zsh"), "a")
	must(t, os.MkdirAll(filepath.Join(home, ".config"), 0o755))
	must(t, os.Symlink(filepath.Join(clone, "zsh"), filepath.Join(home, ".config", "zsh")))
	r := NewRepos(clone)
	if !r.UnderRepoLink(filepath.Join(home, ".config", "zsh", "a.zsh"), home) {
		t.Error("file seen through a linked folder not recognized")
	}
	if r.UnderRepoLink(filepath.Join(home, ".config", "other"), home) {
		t.Error("plain path reported as under a repo link")
	}
}
