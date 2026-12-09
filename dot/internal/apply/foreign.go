package apply

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// ForeignChezmoiError says the default chezmoi config, which the public
// source uses, belongs to another chezmoi source.
type ForeignChezmoiError struct {
	Config string // the chezmoi config file
	Source string // the source it names (or chezmoi's default)
	Named  bool   // the config names Source itself (false: chezmoi's default)
	Repo   string // the public repo clone
}

func (e *ForeignChezmoiError) Error() string {
	how := "names no sourceDir, so it is for chezmoi's default source"
	if e.Named {
		how = "has sourceDir"
	}
	dir := config.Collapse(filepath.Dir(e.Config))
	return fmt.Sprintf("%s belongs to another chezmoi setup: it %s %s, not %s.\n"+
		"The dots public source uses chezmoi's default config and state, so running it now would overwrite that config\n"+
		"and treat files that setup wrote as its own. Either:\n"+
		"  - move that setup aside with its state: mv %s %s.old, then run dots init again;\n"+
		"  - or, if it should become this repo, set sourceDir = %q at the top of %s;\n"+
		"  - or run dots init --force, which moves chezmoi.toml and chezmoistate.boltdb to *.before-dots first.",
		config.Collapse(e.Config), how, config.Collapse(e.Source), config.Collapse(e.Repo),
		dir, dir, e.Repo, config.Collapse(e.Config))
}

// CheckPublicChezmoi returns a *ForeignChezmoiError when chezmoi's default
// config exists and is for a source other than the public repo: it names
// another sourceDir, or names none while chezmoi's default source exists and
// isn't the repo. dots records the repo as sourceDir after chezmoi init
// (RecordPublicSource); a config without sourceDir and no default source
// folder (one written before dots did that) is taken as dots'. Paths compare
// with symlinks resolved.
func CheckPublicChezmoi(cfg config.Config) error {
	path := config.PublicChezmoiConfig()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	}
	src, named, err := config.ChezmoiSourceDir(path)
	if err != nil {
		return err
	}
	if !named {
		src = config.DefaultChezmoiSource()
		if _, err := os.Lstat(src); os.IsNotExist(err) {
			return nil
		}
	}
	if samePath(src, cfg.PublicDir) {
		return nil
	}
	return &ForeignChezmoiError{Config: path, Source: src, Named: named, Repo: cfg.PublicDir}
}

// MovePublicChezmoiAside moves chezmoi's default config and state to
// <name>.before-dots (for dots init --force after CheckPublicChezmoi refused).
// It refuses to overwrite an earlier .before-dots.
func MovePublicChezmoiAside(dryRun bool, p *ui.Printer) error {
	for _, src := range []string{config.PublicChezmoiConfig(), config.PublicChezmoiState()} {
		if _, err := os.Lstat(src); os.IsNotExist(err) {
			continue
		}
		dst := src + ".before-dots"
		if _, err := os.Lstat(dst); err == nil {
			return fmt.Errorf("%s already exists; move it somewhere else first", config.Collapse(dst))
		}
		if dryRun {
			p.Info("would move %s to %s", config.Collapse(src), config.Collapse(dst))
			continue
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
		p.OK("moved %s to %s", config.Collapse(src), config.Collapse(dst))
	}
	return nil
}

// RecordPublicSource adds sourceDir = "<public repo>" at the top of chezmoi's
// default config when it names no source, so the config says whose it is
// (CheckPublicChezmoi reads it) and plain chezmoi commands find the repo.
// dots init calls it after chezmoi init, which regenerates the file from the
// repo's .chezmoi.toml.tmpl.
func RecordPublicSource(cfg config.Config) error {
	path := config.PublicChezmoiConfig()
	_, named, err := config.ChezmoiSourceDir(path)
	if err != nil || named {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("# Added by dots: this config is for the dotfiles repo.\nsourceDir = %q\n", cfg.PublicDir) + string(data)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".chezmoi.toml-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if _, err := tmp.WriteString(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(fi.Mode().Perm()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// samePath compares two paths as written and with symlinks resolved.
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if a == b {
		return true
	}
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}
