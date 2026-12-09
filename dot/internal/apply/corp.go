package apply

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// CorpLink is one file the corp profile links: Source (in the public clone)
// to Target (in $HOME).
type CorpLink struct {
	Source string
	Target string
}

// chezmoiPrefixes are source-name attributes; corp only links plain files.
var chezmoiPrefixes = []string{"create_", "modify_", "remove_", "run_", "symlink_", "encrypted_",
	"private_", "readonly_", "empty_", "executable_", "exact_", "literal_", "external_"}

// CorpLinks lists the contract's Corp table for the public clone at dir:
// home/dot_zshrc, home/dot_config/zsh/*.zsh and home/dot_config/git/config.
func CorpLinks(dir string) []CorpLink {
	home := config.Home()
	src := filepath.Join(dir, "home")
	links := []CorpLink{{filepath.Join(src, "dot_zshrc"), filepath.Join(home, ".zshrc")}}
	zsh, _ := filepath.Glob(filepath.Join(src, "dot_config", "zsh", "*.zsh"))
	sort.Strings(zsh)
	for _, f := range zsh {
		base := filepath.Base(f)
		if hasPrefix(base, chezmoiPrefixes) || strings.HasPrefix(base, "dot_") {
			continue
		}
		links = append(links, CorpLink{f, filepath.Join(home, ".config", "zsh", base)})
	}
	links = append(links, CorpLink{filepath.Join(src, "dot_config", "git", "config"), filepath.Join(home, ".config", "git", "config")})
	return links
}

func hasPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// Corp links the corp files with the safe-apply rule and reports each skip,
// in a Files group. A target named in force is linked anyway, after moving
// what is there to <target>.before-dots. It also removes broken links in
// ~/.config/zsh that point into the clone (files since removed from the
// repo).
func Corp(cfg config.Config, dryRun bool, force map[string]bool, p *ui.Printer) (Result, error) {
	if _, err := os.Stat(filepath.Join(cfg.PublicDir, "home")); err != nil {
		return Result{}, fmt.Errorf("the public repo isn't cloned at %s; run dots init --profile corp", config.Collapse(cfg.PublicDir))
	}
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	var linked, moved, stale []string
	type problem struct{ text, fix string }
	var problems []problem
	for _, l := range CorpLinks(cfg.PublicDir) {
		if _, err := os.Stat(l.Source); err != nil {
			problems = append(problems, problem{config.Collapse(l.Source) + " is missing from the repo, so it isn't linked", "dots update"})
			continue
		}
		res, err := repos.Link(l.Source, l.Target, dryRun)
		if res == fsx.Skipped && err == nil && force[l.Target] {
			var m string
			res, m, err = forceLink(repos, l, dryRun)
			if m != "" {
				moved = append(moved, m)
			}
		}
		t := config.Collapse(l.Target)
		switch {
		case err != nil:
			problems = append(problems, problem{t + " isn't linked: " + err.Error(), ""})
		case res == fsx.Skipped:
			problems = append(problems, problem{t + " is already there and isn't from dots, so dots leaves it alone",
				"dots apply --force " + t + " (moves it to " + t + ".before-dots first)"})
		case res == fsx.Linked:
			linked = append(linked, l.Target)
		}
	}
	// Stale links: ours (into a clone) and broken.
	zdir := filepath.Join(config.Home(), ".config", "zsh")
	entries, _ := os.ReadDir(zdir)
	for _, e := range entries {
		path := filepath.Join(zdir, e.Name())
		dest, err := fsx.LinkDest(path)
		if err != nil || !repos.Contains(dest) {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			continue
		}
		if dryRun || os.Remove(path) == nil {
			stale = append(stale, config.Collapse(path))
		}
	}

	p.Group("Files")
	done, link, remove := p.OK, "linked", "removed"
	if dryRun {
		done, link, remove = p.Info, "would link", "would remove"
	}
	var names []string
	for _, t := range linked {
		names = append(names, config.Collapse(t))
	}
	if len(linked) > 0 {
		done("%s %d: %s", link, len(linked), ui.List(names, 4))
	}
	for _, m := range moved {
		done("%s", m)
	}
	if len(stale) > 0 {
		done("%s %d stale %s: %s", remove, len(stale), plural(len(stale), "link"), ui.List(stale, 4))
	}
	if len(linked)+len(moved)+len(stale)+len(problems) == 0 {
		p.OK("up to date")
	}
	for _, pr := range problems {
		p.Warn("%s", pr.text)
		if pr.fix != "" {
			p.Fix("%s", pr.fix)
		}
	}
	res := Result{}
	if !dryRun {
		for _, t := range linked {
			res.ShellChanged = res.ShellChanged || IsShellFile(t)
		}
	}
	return res, nil
}

// forceLink moves what is at the target aside, to <target>.before-dots, then
// links it. It returns the line saying what it moved.
func forceLink(repos fsx.Repos, l CorpLink, dryRun bool) (fsx.Result, string, error) {
	backup := l.Target + ".before-dots"
	if _, err := os.Lstat(backup); err == nil {
		return fsx.Skipped, "", fmt.Errorf("%s already exists; move it aside first", config.Collapse(backup))
	}
	t, b := config.Collapse(l.Target), config.Collapse(backup)
	if dryRun {
		return fsx.Linked, "would move " + t + " to " + b, nil
	}
	if err := os.Rename(l.Target, backup); err != nil {
		return fsx.Skipped, "", err
	}
	res, err := repos.Link(l.Source, l.Target, false)
	return res, "moved " + t + " to " + b, err
}
