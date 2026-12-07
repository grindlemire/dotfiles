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

// Seams for tests: whether there is a terminal to ask, and the question.
var (
	stdinIsTerminal = func() bool { return run.IsTerminal(os.Stdin) }
	confirm         = run.Confirm
)

// offerAdopt runs after a source's safe apply. For each target the apply
// skipped that dots adopt knows, it asks (default no) whether to adopt it.
// --yes and a run without a terminal never adopt; --dry-run prints what
// adopting would do. A refusal is reported and isn't an error; a failed
// adopt (the original put back) is.
func offerAdopt(o *options, c apply.Chezmoi, repos fsx.Repos) error {
	plan, err := apply.MakePlan(c, repos, nil)
	if err != nil {
		return err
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
		case !stdinIsTerminal():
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
		return fmt.Errorf("adopting failed for %d file(s); see above", failed)
	}
	return nil
}
