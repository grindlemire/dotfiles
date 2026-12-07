// Package apply implements `dots apply`: chezmoi's apply, made safe. It never
// lets chezmoi overwrite something dots didn't put there. See "Safe apply" in
// ../../CONTRACT.md.
package apply

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
)

// Options control a safe apply.
type Options struct {
	DryRun      bool
	Force       []string // targets to apply even if unsafe (any form: ~/x, relative, absolute)
	PublicOnly  bool
	PrivateOnly bool
	Yes         bool      // sets DOT_YES=1 for chezmoi's scripts
	Out         io.Writer // default os.Stdout
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots apply", flag.ContinueOnError)
	var opts Options
	fs.BoolVar(&opts.DryRun, "dry-run", false, "print the plan (chezmoi diff and the skip list) and change nothing")
	force := fs.Bool("force", false, "apply the named targets even if something else is there: dots apply --force <path>...")
	fs.BoolVar(&opts.PublicOnly, "public-only", false, "apply only the public repo")
	fs.BoolVar(&opts.PrivateOnly, "private-only", false, "apply only the private repo")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: dots apply [--dry-run] [--public-only | --private-only] [--force <path>...]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	rest := fs.Args()
	// Flags may follow the forced paths: dots apply --force ~/.zshrc --dry-run.
	for len(rest) > 0 {
		var paths []string
		for len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
			paths = append(paths, rest[0])
			rest = rest[1:]
		}
		opts.Force = append(opts.Force, paths...)
		if len(rest) == 0 {
			break
		}
		if err := fs.Parse(rest); err != nil {
			return 2
		}
		rest = fs.Args()
	}
	if len(opts.Force) > 0 && !*force {
		fmt.Fprintf(os.Stderr, "dots apply: unexpected arguments %q (use --force <path>... to apply named targets anyway)\n", opts.Force)
		return 2
	}
	if *force && len(opts.Force) == 0 {
		fmt.Fprintln(os.Stderr, "dots apply: --force needs at least one path")
		return 2
	}
	if opts.PublicOnly && opts.PrivateOnly {
		fmt.Fprintln(os.Stderr, "dots apply: --public-only and --private-only can't be used together")
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots apply:", err)
		return 1
	}
	if err := Run(cfg, opts); err != nil {
		fmt.Fprintln(os.Stderr, "dots apply:", err)
		return 1
	}
	return 0
}

// Run applies the sources (public, then private) per opts. A missing private
// clone is reported, not an error. On a corp machine it re-links the corp
// files instead.
func Run(cfg config.Config, opts Options) error {
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}
	if cfg.Profile == "corp" {
		if opts.PrivateOnly {
			fmt.Fprintln(out, "dotfiles-private: not used on a corp machine")
			return nil
		}
		_, err := Corp(cfg, opts.DryRun, forceSet(opts.Force), out)
		return err
	}
	force := forceSet(opts.Force)
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	var failed []string
	for _, repo := range cfg.Repos() {
		if (repo.Private && opts.PublicOnly) || (!repo.Private && opts.PrivateOnly) {
			continue
		}
		c := NewChezmoi(cfg, repo, opts.Yes)
		if repo.Private {
			if _, err := os.Stat(repo.Dir); os.IsNotExist(err) {
				fmt.Fprintf(out, "%s: not cloned at %s; skipping (dots init adds it)\n", repo.Name, config.Collapse(repo.Dir))
				continue
			}
		}
		if err := c.Ready(); err != nil {
			fmt.Fprintf(out, "%s: %v\n", repo.Name, err)
			failed = append(failed, repo.Name)
			continue
		}
		if err := ApplySource(c, repos, force, opts.DryRun, out); err != nil {
			fmt.Fprintf(out, "%s: %v\n", repo.Name, err)
			failed = append(failed, repo.Name)
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("failed for %s", strings.Join(failed, ", "))
	}
	return nil
}

// ApplySource makes the safe plan for one source and applies it (or, under
// dryRun, prints it: the skips, the scripts that would run and chezmoi diff).
func ApplySource(c Chezmoi, repos fsx.Repos, force map[string]bool, dryRun bool, out io.Writer) error {
	plan, err := MakePlan(c, repos, force)
	if err != nil {
		return err
	}
	name := c.Repo.Name
	for _, s := range plan.Skips {
		fmt.Fprintln(out, plan.SkipLine(s))
	}
	if len(plan.Hidden) > 0 {
		fmt.Fprintf(out, "%s: also skipped %d target(s) inside the skipped folders above\n", name, len(plan.Hidden))
	}
	changes, scripts := plan.Counts()
	if len(plan.Steps) == 0 {
		fmt.Fprintf(out, "%s: up to date\n", name)
		return nil
	}
	if dryRun {
		fmt.Fprintf(out, "%s: would %s:\n", name, summary("apply", "run", changes, scripts))
		var entries []string
		for _, s := range plan.Steps {
			if s.Kind == KindEntry {
				entries = append(entries, s.Target)
			} else {
				fmt.Fprintf(out, "  would run: %s\n", config.Collapse(s.Target))
			}
		}
		if len(entries) == 0 {
			return nil
		}
		diff, err := c.Output(append([]string{"diff", "--no-pager", "--recursive=false"}, entries...)...)
		if err != nil {
			return err
		}
		if diff != "" {
			fmt.Fprintln(out, diff)
		}
		return nil
	}
	if err := ApplyTargets(c, plan.Targets()...); err != nil {
		return err
	}
	if changes == 0 {
		fmt.Fprintf(out, "%s: up to date (%s)\n", name, summary("", "ran", 0, scripts))
	} else {
		fmt.Fprintf(out, "%s: %s\n", name, summary("applied", "ran", changes, scripts))
	}
	return nil
}

// ApplyTargets has chezmoi apply exactly the named targets, replacing
// whatever is there: chezmoi apply --force --recursive=false <targets...>.
// Callers decide first that each target is safe (or forced).
func ApplyTargets(c Chezmoi, targets ...string) error {
	return c.Stream(append([]string{"apply", "--force", "--recursive=false"}, targets...)...)
}

// summary renders "applied 3 changes, ran 1 script", leaving out zero parts.
func summary(applyVerb, runVerb string, changes, scripts int) string {
	var parts []string
	if changes > 0 {
		parts = append(parts, fmt.Sprintf("%s %d %s", applyVerb, changes, plural(changes, "change")))
	}
	if scripts > 0 {
		parts = append(parts, fmt.Sprintf("%s %d %s", runVerb, scripts, plural(scripts, "script")))
	}
	return strings.Join(parts, ", ")
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func forceSet(paths []string) map[string]bool {
	force := map[string]bool{}
	for _, f := range paths {
		force[absTarget(f)] = true
	}
	return force
}

func absTarget(p string) string {
	p = config.Expand(p)
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}
