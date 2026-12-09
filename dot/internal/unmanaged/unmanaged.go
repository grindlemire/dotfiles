// Package unmanaged implements `dots unmanaged`: dotfiles at the top of $HOME
// and entries in ~/.config that neither source manages. See
// ../../CONTRACT.md.
package unmanaged

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots unmanaged", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: dots unmanaged")
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots unmanaged:", err)
		return 1
	}
	managed, err := Managed(cfg, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots unmanaged:", err)
		return 1
	}
	Print(cfg, managed, os.Stdout)
	return 0
}

// Managed is the union of every target either source manages (or, on a corp
// machine, the corp links). A source that can't be read is reported to
// errOut and left out.
func Managed(cfg config.Config, errOut io.Writer) (map[string]bool, error) {
	set := map[string]bool{}
	if cfg.Profile == "corp" {
		for _, l := range apply.CorpLinks(cfg.PublicDir) {
			set[l.Target] = true
		}
		return set, nil
	}
	read := 0
	for _, repo := range cfg.Repos() {
		c := apply.NewChezmoi(cfg, repo, false)
		if err := c.Ready(); err != nil {
			if !repo.Private {
				return nil, err
			}
			continue
		}
		out, err := c.Output("managed", "--include", "all", "--path-style", "absolute")
		if err != nil {
			fmt.Fprintf(errOut, "dots unmanaged: couldn't read what the %s repo manages, so it's left out\n", repoWord(repo))
			continue
		}
		read++
		for _, l := range strings.Split(out, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				set[l] = true
			}
		}
	}
	if read == 0 {
		return nil, fmt.Errorf("couldn't read what either repo manages")
	}
	return set, nil
}

func repoWord(r config.Repo) string {
	if r.Private {
		return "private"
	}
	return "public"
}

// noise is skipped: caches, history and OS litter, not config.
var noise = map[string]bool{
	".cache": true, ".local": true, ".DS_Store": true, ".Trash": true, ".CFUserTextEncoding": true,
	".localized": true, ".cups": true, ".zsh_sessions": true, ".lesshst": true, ".viminfo": true,
	".wget-hsts": true, ".npm": true, ".nvm": true, ".rustup": true, ".gradle": true, ".m2": true,
	".cpan": true, ".oh-my-zsh": true, ".zcompcache": true, ".Xauthority": true, ".sudo_as_admin_successful": true,
	".pki": true, ".dbus": true,
}

func isNoise(name string) bool {
	return noise[name] || strings.HasPrefix(name, ".zcompdump") || strings.HasSuffix(name, "history") ||
		strings.HasSuffix(name, "_history") || strings.HasSuffix(name, ".swp")
}

// Find lists the unmanaged entries: top-level dotfiles in $HOME and entries
// in ~/.config. An entry counts as managed if it, or anything inside it, is
// managed.
func Find(managed map[string]bool) (home, xdg []string) {
	h := config.Home()
	covered := func(p string) bool {
		if managed[p] {
			return true
		}
		prefix := p + string(filepath.Separator)
		for m := range managed {
			if strings.HasPrefix(m, prefix) {
				return true
			}
		}
		return false
	}
	// dots' own config and chezmoi's, which no source manages.
	own := map[string]bool{
		filepath.Join(h, ".config"):                    true,
		filepath.Join(h, ".config", "dots"):            true,
		filepath.Join(h, ".config", "chezmoi"):         true,
		filepath.Join(h, ".config", "chezmoi-private"): true,
	}
	scan := func(dir string, dotOnly bool) []string {
		var out []string
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			name := e.Name()
			if (dotOnly && !strings.HasPrefix(name, ".")) || isNoise(name) {
				continue
			}
			p := filepath.Join(dir, name)
			if own[p] || covered(p) {
				continue
			}
			out = append(out, p)
		}
		sort.Strings(out)
		return out
	}
	return scan(h, true), scan(filepath.Join(h, ".config"), false)
}

// Print writes the report: each folder's count, then its entries.
func Print(cfg config.Config, managed map[string]bool, out io.Writer) {
	home, xdg := Find(managed)
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	p := ui.New(out)
	show := func(label, where string, paths []string) {
		p.Group(label)
		if len(paths) == 0 {
			p.OK("nothing unmanaged in %s", where)
			return
		}
		p.Info("%d in %s that neither repo manages", len(paths), where)
		for _, path := range paths {
			note := ""
			if s, err := repos.Inspect(path); err == nil && (s == fsx.RepoLink || s == fsx.BrokenLink) {
				if dest, err := fsx.LinkDest(path); err == nil && repos.Contains(dest) {
					note = "  (a link into a repo, left by the old install scripts)"
				}
			}
			p.Detail("%s%s", config.Collapse(path), note)
		}
	}
	show("Home", "~", home)
	show("Config", "~/.config", xdg)
	if len(home)+len(xdg) > 0 {
		p.Blank()
		fmt.Fprintln(out, "  to manage one: dots add <path>")
	}
}
