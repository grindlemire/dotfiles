// Package update implements `dots update`: fetch both repos, fast-forward
// them when that's safe, and apply. The setup scripts the apply runs install
// what is new (tools, packages). See ../../CONTRACT.md.
package update

import (
	"flag"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fetch"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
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
	p := ui.New(os.Stdout)
	res, err := Run(cfg, *dryRun, p)
	if err != nil {
		p.Summary("")
		fmt.Fprintln(os.Stderr, "dots update:", err)
		return 1
	}
	p.Summary(apply.Done(*dryRun, res.ShellChanged))
	return 0
}

// Run updates the repos and applies them, printing a Repos group and the
// apply's groups.
func Run(cfg config.Config, dryRun bool, p *ui.Printer) (apply.Result, error) {
	var pulled []Pulled
	for _, repo := range cfg.Repos() {
		if !run.IsRepo(repo.Dir) {
			if repo.Private {
				pulled = append(pulled, Pulled{Name: repo.Name, Mark: ui.Info,
					Text: repo.Name + " isn't cloned (dots init adds it)"})
				continue
			}
			return apply.Result{}, fmt.Errorf("%s isn't cloned at %s; run dots init", repo.Name, config.Collapse(repo.Dir))
		}
		pulled = append(pulled, Pull(repo, dryRun))
	}
	p.Group("Repos")
	PrintRepos(p, pulled, dryRun)
	if !dryRun {
		_ = fetch.WriteStamp()
	}
	res, err := apply.Run(cfg, apply.Options{DryRun: dryRun, UI: p})
	failed := err != nil
	for _, r := range pulled {
		res.ShellChanged = res.ShellChanged || r.ShellChanged
		failed = failed || r.Mark == ui.Fail
	}
	if failed {
		return res, fmt.Errorf("finished with errors (see above)")
	}
	return res, nil
}

// Pulled is what updating one repo did, or under a dry run would do.
type Pulled struct {
	Name         string
	New          int     // commits it moved forward by
	ShellChanged bool    // those commits change a shell file
	Mark         ui.Mark // OK: up to date or moved; Warn: left as it is; Fail: couldn't fetch
	Text         string  // the line for anything but OK
	Fix          string
	Detail       string // what the failing command said
}

// Pull fetches repo and fast-forwards it to its upstream when it is on its
// default branch with a clean tree. Anything else is reported and left alone.
func Pull(repo config.Repo, dryRun bool) Pulled {
	g := run.Runner{Dir: repo.Dir, Env: []string{"GIT_TERMINAL_PROMPT=0"}}
	if _, err := g.Output("git", "fetch", "--quiet"); err != nil {
		return Pulled{Name: repo.Name, Mark: ui.Fail, Text: "couldn't fetch " + repo.Name,
			Fix: "dots update (once the network is back)", Detail: err.Error()}
	}
	return FastForward(repo, dryRun)
}

// FastForward moves repo up to its upstream as last fetched, without
// fetching, when it is on its default branch with a clean tree. Anything
// else is reported and left alone.
func FastForward(repo config.Repo, dryRun bool) Pulled {
	dir, name := repo.Dir, repo.Name
	d := config.Collapse(dir)
	left := func(why, fix string) Pulled {
		return Pulled{Name: name, Mark: ui.Warn, Text: name + " " + why + ", so dots leaves it as it is", Fix: fix}
	}
	branch := run.CurrentBranch(dir)
	def := run.DefaultBranch(dir)
	main := def
	if main == "" {
		main = "main"
	}
	switch {
	case branch == "":
		return left("isn't on a branch", "git -C "+d+" switch "+main)
	case def != "" && branch != def:
		return left("is on branch "+branch+", not "+def, "git -C "+d+" switch "+def)
	}
	if dirty, err := run.DirtyTracked(dir); err != nil {
		return Pulled{Name: name, Mark: ui.Fail, Text: "couldn't tell whether " + name + " has uncommitted changes",
			Fix: "git -C " + d + " status", Detail: err.Error()}
	} else if dirty != "" {
		return left("has uncommitted changes", "commit or stash them (git -C "+d+" status), then dots update")
	}
	n, ok := run.Behind(dir)
	if !ok {
		return left("tracks no remote branch", "git -C "+d+" branch --set-upstream-to origin/"+branch)
	}
	if n == 0 || dryRun {
		return Pulled{Name: name, New: n}
	}
	g := run.Runner{Dir: dir}
	old, _ := g.Output("git", "rev-parse", "HEAD")
	if _, err := g.Output("git", "merge", "--ff-only", "--quiet", "@{u}"); err != nil {
		return left("has commits of its own, or an untracked file in the way", "git -C "+d+" status")
	}
	changed, _ := g.Output("git", "diff", "--name-only", old, "HEAD")
	return Pulled{Name: name, New: n, ShellChanged: touchesShell(changed)}
}

// touchesShell reports whether any of the repo paths (one per line) is a
// shell startup file or one ~/.zshrc sources.
func touchesShell(paths string) bool {
	for _, p := range strings.Split(paths, "\n") {
		base := path.Base(p)
		if strings.Contains(p, "dot_config/zsh/") || strings.Contains(base, "dot_zsh") ||
			strings.Contains(base, "dot_zprofile") || strings.Contains(base, "dot_zlogin") {
			return true
		}
	}
	return false
}

// PrintRepos prints the repos' lines in the current group: one line for the
// repos that are fine, then a line (and fix) for each that was left alone or
// failed.
func PrintRepos(p *ui.Printer, pulled []Pulled, dryRun bool) {
	var fine []string
	moved := false
	for _, r := range pulled {
		if r.Mark != ui.OK {
			continue
		}
		switch {
		case r.New == 0:
			fine = append(fine, r.Name+" up to date")
		case dryRun:
			fine = append(fine, fmt.Sprintf("%s would get %d new %s", r.Name, r.New, commits(r.New)))
			moved = true
		default:
			fine = append(fine, fmt.Sprintf("%s %d new %s", r.Name, r.New, commits(r.New)))
		}
	}
	if len(fine) > 0 {
		if moved {
			p.Info("%s", strings.Join(fine, ", "))
		} else {
			p.OK("%s", strings.Join(fine, ", "))
		}
		if moved {
			p.Detail("what follows is for what is checked out now, before those commits")
		}
	}
	for _, r := range pulled {
		if r.Mark == ui.OK {
			continue
		}
		p.Line(r.Mark, "%s", r.Text)
		if r.Detail != "" {
			for _, l := range strings.Split(r.Detail, "\n") {
				p.Detail("%s", l)
			}
		}
		if r.Fix != "" {
			p.Fix("%s", r.Fix)
		}
	}
}

func commits(n int) string {
	if n == 1 {
		return "commit"
	}
	return "commits"
}
