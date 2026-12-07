package initcmd

import (
	"fmt"
	"os"

	"github.com/grindlemire/dotfiles/dot/internal/adopt"
	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/run"
)

// confirm asks the adopt question; tests replace it. Whether there is a
// terminal to ask on is run.StdinIsTerminal: answers are read from stdin, so
// a stdout piped to tee still gets the question.
var confirm = run.Confirm

// offerAdopt runs after a source's safe apply. For each target the apply
// skipped that dots adopt knows, it asks (default no) whether to adopt it.
// --yes and a run without a terminal never adopt; --dry-run prints what
// adopting would do. A refusal is reported and isn't an error; a failed
// adopt (the original put back) is. Errors are printed here, so it returns
// errReported.
func offerAdopt(o *options, c apply.Chezmoi, repos fsx.Repos) error {
	plan, err := apply.MakePlan(c, repos, nil)
	if err != nil {
		fmt.Printf("%s: not offering dots adopt: can't read the plan: %v\n", c.Repo.Name, err)
		return errReported
	}
	failed := 0
	for _, a := range adopt.Candidates(plan) {
		p := config.Collapse(a.Target)
		var err error
		switch {
		case o.yes:
			fmt.Printf("%s: not adopted (--yes never adopts); dots adopt %s keeps its settings and switches to the managed file\n", p, p)
			continue
		case o.dryRun:
			fmt.Printf("dots init would ask whether to adopt %s (default no):\n", p)
			err = adopt.Target(c, plan, a, true, os.Stdout)
		case !run.StdinIsTerminal():
			fmt.Printf("%s: not adopted (no terminal to ask); dots adopt %s keeps its settings and switches to the managed file\n", p, p)
			continue
		default:
			q := fmt.Sprintf("Adopt %s? Its contents move to %s and keep working, the managed file takes its place, and a copy is kept at %s.",
				p, config.Collapse(a.Local), p+".before-dots")
			if !confirm(q, false) {
				fmt.Printf("%s: left as it is\n", p)
				continue
			}
			err = adopt.Target(c, plan, a, false, os.Stdout)
		}
		if err != nil {
			fmt.Printf("%s: not adopted: %v\n", p, err)
			if !adopt.IsRefusal(err) {
				failed++
			}
		}
	}
	if failed > 0 {
		fmt.Printf("%s: adopting failed for %d file(s); see above\n", c.Repo.Name, failed)
		return errReported
	}
	return nil
}

// adoptSkipped says, for each target the source's plan skips that dots adopt
// could take over, that it wasn't offered and why: the adopt step only runs
// after a safe apply that worked.
func adoptSkipped(c apply.Chezmoi, repos fsx.Repos, why string) {
	plan, err := apply.MakePlan(c, repos, nil)
	if err != nil {
		fmt.Printf("%s: not offering dots adopt: %s, and the plan can't be read now (%v)\n", c.Repo.Name, why, err)
		return
	}
	for _, a := range adopt.Candidates(plan) {
		p := config.Collapse(a.Target)
		fmt.Printf("%s: not offered for adopting: %s; once dots apply works, dots adopt %s keeps its settings and switches to the managed file\n", p, why, p)
	}
}
