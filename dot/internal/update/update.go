// Package update implements `dots update`: fetch both repos, fast-forward
// them when that's safe, apply, and install new tools. See ../../CONTRACT.md.
package update

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fetch"
	"github.com/grindlemire/dotfiles/dot/internal/run"
)

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots update", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "fetch, then print what would change without changing anything")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: dots update [--dry-run]")
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots update:", err)
		return 1
	}
	if err := Run(cfg, *dryRun, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "dots update:", err)
		return 1
	}
	return 0
}

// Run updates the repos, applies them and (full profile) runs mise install.
func Run(cfg config.Config, dryRun bool, out io.Writer) error {
	failed := false
	for _, repo := range cfg.Repos() {
		if !run.IsRepo(repo.Dir) {
			if repo.Private {
				fmt.Fprintf(out, "%s: not cloned; skipping (dots init adds it)\n", repo.Name)
				continue
			}
			return fmt.Errorf("%s isn't cloned at %s; run dots init", repo.Name, config.Collapse(repo.Dir))
		}
		if err := Pull(repo, dryRun, out); err != nil {
			fmt.Fprintf(out, "%s: %v\n", repo.Name, err)
			failed = true
		}
	}
	if dryRun {
		fmt.Fprintln(out, "(the apply plan below is for what is checked out now, before any fast-forward)")
	} else {
		_ = fetch.WriteStamp()
	}
	if err := apply.Run(cfg, apply.Options{DryRun: dryRun, Out: out}); err != nil {
		fmt.Fprintln(out, err)
		failed = true
	}
	if cfg.Profile == "full" {
		if apply.SkipTools() {
			fmt.Fprintln(out, "mise: DOTS_SKIP_TOOLS=1, skipping mise install")
		} else if !run.Has("mise") {
			fmt.Fprintln(out, "mise isn't installed; skipping mise install (dots init installs it)")
		} else {
			r := run.Runner{DryRun: dryRun, Out: out}
			if err := r.Run("mise", "install"); err != nil {
				fmt.Fprintln(out, "mise install:", err)
				failed = true
			}
		}
	}
	if failed {
		return fmt.Errorf("finished with errors (see above)")
	}
	return nil
}

// Pull fetches repo and fast-forwards it to its upstream when it is on its
// default branch with a clean tree. Anything else is reported and left alone.
func Pull(repo config.Repo, dryRun bool, out io.Writer) error {
	g := run.Runner{Dir: repo.Dir, Env: []string{"GIT_TERMINAL_PROMPT=0"}}
	if _, err := g.Output("git", "fetch", "--quiet"); err != nil {
		return fmt.Errorf("fetch failed: %w", err)
	}
	return FastForward(repo, dryRun, out)
}

// FastForward moves repo up to its upstream as last fetched, without
// fetching, when it is on its default branch with a clean tree. Anything
// else is reported and left alone.
func FastForward(repo config.Repo, dryRun bool, out io.Writer) error {
	dir := repo.Dir
	g := run.Runner{Dir: dir}
	branch := run.CurrentBranch(dir)
	def := run.DefaultBranch(dir)
	switch {
	case branch == "":
		fmt.Fprintf(out, "%s: HEAD is detached; not updating it\n", repo.Name)
		return nil
	case def != "" && branch != def:
		fmt.Fprintf(out, "%s: on branch %s, not %s; not updating it\n", repo.Name, branch, def)
		return nil
	}
	if dirty, err := run.DirtyTracked(dir); err != nil {
		return err
	} else if dirty != "" {
		fmt.Fprintf(out, "%s: has uncommitted changes; not updating it (see dots status)\n", repo.Name)
		return nil
	}
	n, ok := run.Behind(dir)
	if !ok {
		fmt.Fprintf(out, "%s: branch %s has no upstream; not updating it\n", repo.Name, branch)
		return nil
	}
	if n == 0 {
		fmt.Fprintf(out, "%s: up to date with upstream\n", repo.Name)
		return nil
	}
	if dryRun {
		fmt.Fprintf(out, "%s: would fast-forward %d commit(s)\n", repo.Name, n)
		return nil
	}
	if _, err := g.Output("git", "merge", "--ff-only", "--quiet", "@{u}"); err != nil {
		fmt.Fprintf(out, "%s: can't fast-forward (local commits, or an untracked file in the way?); not updating it\n", repo.Name)
		return nil
	}
	fmt.Fprintf(out, "%s: fast-forwarded %d commit(s)\n", repo.Name, n)
	return nil
}
