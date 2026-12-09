// Package status implements `dots status`: uncommitted changes in each repo,
// what dots apply would change for each source, and what it skips. See
// ../../CONTRACT.md.
package status

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// maxNamed is how many files or steps a line names before counting the rest.
const maxNamed = 5

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots status", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprintln(os.Stderr, "usage: dots status") }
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
	p := ui.New(out)
	ok := true
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	for _, repo := range cfg.Repos() {
		p.Group(label(repo))
		if !run.IsRepo(repo.Dir) {
			p.Warn("not cloned at %s", config.Collapse(repo.Dir))
			p.Fix("dots init")
			continue
		}
		if !printDirty(p, repo) {
			ok = false
		}
		if cfg.Profile == "corp" {
			printCorp(p, cfg)
			continue
		}
		c := apply.NewChezmoi(cfg, repo, false)
		if err := c.Ready(); err != nil {
			p.Warn("not set up on this machine yet")
			p.Fix("dots init")
			continue
		}
		plan, err := apply.MakePlan(c, repos, nil)
		if err != nil {
			p.Fail("couldn't work out what dots apply would change")
			p.Detail("%v", err)
			ok = false
			continue
		}
		printPlan(p, plan)
	}
	p.Summary("")
	return ok
}

// label is the group label for a repo.
func label(r config.Repo) string {
	if r.Private {
		return "Private"
	}
	return "Public"
}

// printDirty reports the repo's uncommitted changes; false when git failed.
func printDirty(p *ui.Printer, repo config.Repo) bool {
	dirty, err := run.Dirty(repo.Dir)
	switch {
	case err != nil:
		p.Fail("couldn't read the repo at %s", config.Collapse(repo.Dir))
		p.Detail("%v", err)
		return false
	case dirty == "":
		p.OK("nothing uncommitted")
		return true
	}
	var files []string
	for _, l := range strings.Split(dirty, "\n") {
		if f := strings.TrimSpace(l); len(f) > 3 {
			files = append(files, strings.TrimSpace(f[2:]))
		}
	}
	p.Warn("%s uncommitted in %s: %s", count(len(files), "file", "files"), config.Collapse(repo.Dir), ui.List(files, maxNamed))
	return true
}

// printPlan reports what dots apply would do, the way dots apply decides it:
// the files it changes, the setup steps it runs, and the targets it leaves
// alone (each with how to take it over).
func printPlan(p *ui.Printer, plan *apply.Plan) {
	var files, steps []string
	for _, s := range plan.Steps {
		if s.Kind == apply.KindScript {
			steps = append(steps, stepName(s.Target))
		} else {
			files = append(files, config.Collapse(s.Target))
		}
	}
	if len(files) == 0 && len(steps) == 0 && len(plan.Skips) == 0 {
		p.Info("nothing for dots apply to do")
		return
	}
	if len(files) > 0 {
		p.Info("%s change on the next dots apply: %s", count(len(files), "file", "files"), ui.List(files, maxNamed))
	}
	if len(steps) > 0 {
		p.Info("%s run on the next dots apply: %s", count(len(steps), "setup step", "setup steps"), ui.List(steps, maxNamed))
	}
	for _, t := range plan.Skips {
		printSkip(p, plan, t)
	}
	if n := len(plan.Hidden); n > 0 {
		p.Info("%s inside those left alone too", count(n, "file", "files"))
	}
}

// printSkip says why dots apply leaves a target alone and how to take it
// over.
func printSkip(p *ui.Printer, plan *apply.Plan, target string) {
	t := config.Collapse(target)
	if on, ok := plan.Blocked[target]; ok {
		p.Warn("%s waits until dots manages %s", t, config.Collapse(on))
		return
	}
	reason, hasReason := plan.Reasons[target]
	switch {
	case hasReason && reason == apply.AdoptSkipMessage(target):
		p.Warn("%s was here before dots, so dots leaves it alone", t)
		p.Fix("dots adopt %s", t)
	case hasReason:
		p.Warn("%s links outside the dotfiles, so dots leaves it alone", t)
		p.Detail("dots apply --force %s would replace the link with a file", t)
	default:
		p.Warn("%s was here before dots, so dots leaves it alone", t)
		p.Fix("dots apply --force %s", t)
		p.Detail("that replaces it; to keep it, move it aside first")
	}
}

// stepName turns a setup script's target (~/40-claude.sh) into what it sets
// up (Claude).
func stepName(target string) string {
	n := strings.TrimSuffix(filepath.Base(target), filepath.Ext(target))
	n = strings.TrimLeft(n, "0123456789")
	n = strings.TrimPrefix(n, "-")
	if friendly, ok := stepNames[n]; ok {
		return friendly
	}
	return strings.ReplaceAll(n, "-", " ")
}

// stepNames are the public repo's setup scripts by what they set up.
var stepNames = map[string]string{
	"packages":        "packages",
	"mise":            "tools",
	"macos":           "macOS settings",
	"claude":          "Claude",
	"skills-disabled": "skills",
}

// printCorp reports corp links that aren't in place.
func printCorp(p *ui.Printer, cfg config.Config) {
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	var missing []string
	for _, l := range apply.CorpLinks(cfg.PublicDir) {
		if res, err := repos.Link(l.Source, l.Target, true); err != nil || res != fsx.Unchanged {
			missing = append(missing, config.Collapse(l.Target))
		}
	}
	if len(missing) == 0 {
		p.OK("every link in place")
		return
	}
	p.Warn("%s not in place: %s", count(len(missing), "link", "links"), ui.List(missing, maxNamed))
	p.Fix("dots apply")
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
