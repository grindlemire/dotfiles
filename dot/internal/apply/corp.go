package apply

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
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

// Corp links the corp files with the safe-apply rule and reports each skip.
// A target named in force is linked anyway, after moving what is there to
// <target>.before-dots. It also removes broken links in ~/.config/zsh that
// point into the clone (files since removed from the repo). It returns the
// number of skips.
func Corp(cfg config.Config, dryRun bool, force map[string]bool, out io.Writer) (skips int, err error) {
	if _, err := os.Stat(filepath.Join(cfg.PublicDir, "home")); err != nil {
		return 0, fmt.Errorf("the public repo isn't cloned at %s; run dots init --profile corp", config.Collapse(cfg.PublicDir))
	}
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	verb := map[bool]string{false: "linked", true: "would link"}[dryRun]
	linked := 0
	for _, l := range CorpLinks(cfg.PublicDir) {
		if _, err := os.Stat(l.Source); err != nil {
			fmt.Fprintf(out, "missing in the repo: %s (not linked)\n", config.Collapse(l.Source))
			continue
		}
		res, err := repos.Link(l.Source, l.Target, dryRun)
		if res == fsx.Skipped && err == nil && force[l.Target] {
			res, err = forceLink(repos, l, dryRun, out)
		}
		switch {
		case err != nil:
			fmt.Fprintf(out, "skip: %s: %v\n", config.Collapse(l.Target), err)
			skips++
		case res == fsx.Skipped:
			fmt.Fprintln(out, SkipMessage(l.Target))
			skips++
		case res == fsx.Linked:
			fmt.Fprintf(out, "%s %s\n", verb, config.Collapse(l.Target))
			linked++
		}
	}
	// Stale links: ours (into a clone) and broken.
	zdir := filepath.Join(config.Home(), ".config", "zsh")
	entries, _ := os.ReadDir(zdir)
	for _, e := range entries {
		p := filepath.Join(zdir, e.Name())
		dest, err := fsx.LinkDest(p)
		if err != nil || !repos.Contains(dest) {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			continue
		}
		if dryRun {
			fmt.Fprintf(out, "would remove stale link %s\n", config.Collapse(p))
			continue
		}
		if err := os.Remove(p); err == nil {
			fmt.Fprintf(out, "removed stale link %s\n", config.Collapse(p))
		}
	}
	if linked == 0 && skips == 0 {
		fmt.Fprintln(out, "dotfiles: up to date")
	}
	return skips, nil
}

// forceLink moves what is at the target aside, to <target>.before-dots, then
// links it.
func forceLink(repos fsx.Repos, l CorpLink, dryRun bool, out io.Writer) (fsx.Result, error) {
	backup := l.Target + ".before-dots"
	if _, err := os.Lstat(backup); err == nil {
		return fsx.Skipped, fmt.Errorf("%s already exists; move it aside first", config.Collapse(backup))
	}
	if dryRun {
		fmt.Fprintf(out, "would move %s to %s\n", config.Collapse(l.Target), config.Collapse(backup))
		return fsx.Linked, nil
	}
	if err := os.Rename(l.Target, backup); err != nil {
		return fsx.Skipped, err
	}
	fmt.Fprintf(out, "moved %s to %s\n", config.Collapse(l.Target), config.Collapse(backup))
	return repos.Link(l.Source, l.Target, false)
}
