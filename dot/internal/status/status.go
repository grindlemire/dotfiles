// Package status implements `dots status`: uncommitted changes in each repo,
// what dots apply would change for each source, and what it skips. See
// ../../CONTRACT.md.
package status

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/run"
)

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots status", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: dots status")
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots status:", err)
		return 1
	}
	if !Print(cfg, os.Stdout) {
		return 1
	}
	return 0
}

// Print writes the report and returns false if something couldn't be read.
func Print(cfg config.Config, out io.Writer) bool {
	ok := true
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	for _, repo := range cfg.Repos() {
		label := fmt.Sprintf("%s (%s)", repo.Name, config.Collapse(repo.Dir))
		if !run.IsRepo(repo.Dir) {
			fmt.Fprintf(out, "%s: not cloned\n\n", label)
			continue
		}
		dirty, err := run.Dirty(repo.Dir)
		switch {
		case err != nil:
			fmt.Fprintf(out, "%s: git status failed: %v\n", label, err)
			ok = false
		case dirty == "":
			fmt.Fprintf(out, "%s: no uncommitted changes\n", label)
		default:
			fmt.Fprintf(out, "%s: uncommitted changes:\n%s\n", label, indent(dirty))
		}
		if cfg.Profile == "corp" {
			printCorp(cfg, out)
			fmt.Fprintln(out)
			continue
		}
		c := apply.NewChezmoi(cfg, repo, false)
		if err := c.Ready(); err != nil {
			fmt.Fprintf(out, "%s chezmoi: %v\n\n", repo.Name, err)
			continue
		}
		st, err := c.Status()
		var plan *apply.Plan
		if err == nil {
			plan, err = apply.MakePlan(c, repos, nil)
		}
		if err != nil {
			fmt.Fprintf(out, "%s chezmoi: status failed: %v\n", repo.Name, err)
			ok = false
		} else {
			printPlan(out, repo.Name, st, plan)
		}
		fmt.Fprintln(out)
	}
	return ok
}

// printPlan splits chezmoi's status the way dots apply does: what it would
// change, and what it skips (with the reason and, for a config dots adopt
// can take over, the adopt hint).
func printPlan(out io.Writer, name string, status []apply.StatusLine, plan *apply.Plan) {
	held := map[string]bool{}
	for _, t := range plan.Skips {
		held[t] = true
	}
	for _, t := range plan.Hidden {
		held[t] = true
	}
	var changes []string
	for _, st := range status {
		if !held[st.Target] {
			changes = append(changes, fmt.Sprintf("%c%c %s", st.Last, st.Next, config.Collapse(st.Target)))
		}
	}
	if len(changes) == 0 {
		fmt.Fprintf(out, "%s chezmoi: nothing to apply\n", name)
	} else {
		fmt.Fprintf(out, "%s chezmoi: dots apply would change (first column: changed since chezmoi wrote it; second: what apply does):\n%s\n",
			name, indent(strings.Join(changes, "\n")))
	}
	if len(plan.Skips) == 0 {
		return
	}
	var skips []string
	for _, t := range plan.Skips {
		skips = append(skips, plan.SkipLine(t))
	}
	if len(plan.Hidden) > 0 {
		skips = append(skips, fmt.Sprintf("also skipped: %d target(s) inside the skipped folders above", len(plan.Hidden)))
	}
	fmt.Fprintf(out, "%s chezmoi: dots apply skips:\n%s\n", name, indent(strings.Join(skips, "\n")))
}

// printCorp reports corp links that aren't in place.
func printCorp(cfg config.Config, out io.Writer) {
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	var missing []string
	for _, l := range apply.CorpLinks(cfg.PublicDir) {
		if res, err := repos.Link(l.Source, l.Target, true); err != nil || res != fsx.Unchanged {
			missing = append(missing, config.Collapse(l.Target))
		}
	}
	if len(missing) == 0 {
		fmt.Fprintln(out, "corp links: all in place")
		return
	}
	fmt.Fprintf(out, "corp links not in place (dots apply links what is safe):\n%s\n", indent(strings.Join(missing, "\n")))
}

func indent(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n")
}
