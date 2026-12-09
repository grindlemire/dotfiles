package initcmd

import (
	"fmt"

	"github.com/grindlemire/dotfiles/dot/internal/adopt"
	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// confirm asks the adopt question; tests replace it and see the question
// alone. Whether there is a terminal to ask on is run.StdinIsTerminal:
// answers are read from stdin, so a stdout piped to tee still gets the
// question.
var confirm = func(q string, def bool) bool { return run.Confirm(askLine(q), def) }

// offerAdopt runs after the Files group. For each target the source's safe
// apply skipped that dots adopt knows, it asks (default no) whether to adopt
// it, on the lines under the Files group. --yes and a run without a terminal
// never adopt; --dry-run prints what adopting would do. A refusal is
// reported and isn't an error; a failed adopt (the original put back) is.
// Errors are printed here, so it returns errReported.
func offerAdopt(o *options, c apply.Chezmoi, repos fsx.Repos) error {
	out := o.out()
	plan, err := apply.MakePlan(c, repos, nil)
	if err != nil {
		out.Fail("can't offer dots adopt for %s: can't read its plan", c.Repo.Name)
		out.Detail("%v", err)
		return errReported
	}
	failed := 0
	for _, a := range adopt.Candidates(plan) {
		p := config.Collapse(a.Target)
		later := "dots adopt " + p + " keeps its settings and switches to the managed file"
		var err error
		switch {
		case o.yes:
			out.Info("%s not adopted (--yes never adopts)", p)
			out.Detail("%s", later)
			continue
		case o.dryRun:
			out.Line(ui.Ask, "would ask whether to adopt %s (default no)", p)
			err = adopt.Target(c, plan, a, true, out)
		case !run.StdinIsTerminal():
			out.Info("%s not adopted (no terminal to ask)", p)
			out.Detail("%s", later)
			continue
		default:
			q := fmt.Sprintf("Adopt %s? Its contents move to %s and keep working, the managed file takes its place, and a copy is kept at %s.",
				p, config.Collapse(a.Local), p+".before-dots")
			if !confirm(q, false) {
				out.Info("%s left as it is", p)
				continue
			}
			err = adopt.Target(c, plan, a, false, out)
		}
		if err != nil {
			adopt.Report(out, err)
			if !adopt.IsRefusal(err) {
				failed++
			}
		}
	}
	if failed > 0 {
		return errReported
	}
	return nil
}

// adoptSkipped says, for each target the source's plan skips that dots adopt
// could take over, that it wasn't offered and why: the adopt step only runs
// after a safe apply that worked.
func adoptSkipped(out *ui.Printer, c apply.Chezmoi, repos fsx.Repos, why string) {
	plan, err := apply.MakePlan(c, repos, nil)
	if err != nil {
		out.Info("dots adopt isn't offered for %s: %s, and its plan can't be read now", c.Repo.Name, why)
		out.Detail("%v", err)
		return
	}
	for _, a := range adopt.Candidates(plan) {
		p := config.Collapse(a.Target)
		out.Info("%s isn't offered for adopting: %s", p, why)
		out.Detail("once dots apply works, dots adopt %s keeps its settings and switches to the managed file", p)
	}
}
