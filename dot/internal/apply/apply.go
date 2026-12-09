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
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// Options control a safe apply.
type Options struct {
	DryRun      bool
	Verbose     bool     // name every file; under DryRun also show each file's changes
	Force       []string // targets to apply even if unsafe (any form: ~/x, relative, absolute)
	PublicOnly  bool
	PrivateOnly bool
	Yes         bool        // sets DOT_YES=1 for chezmoi's scripts
	Out         io.Writer   // default os.Stdout; unused when UI is set
	UI          *ui.Printer // prints through this when set, so the caller can add groups and the summary
}

// Result is what a safe apply changed that the summary mentions.
type Result struct {
	ShellChanged bool // a shell startup file changed: a new terminal picks it up
}

func (o Options) printer() *ui.Printer {
	if o.UI != nil {
		return o.UI
	}
	out := o.Out
	if out == nil {
		out = os.Stdout
	}
	p := ui.New(out)
	p.Verbose = o.Verbose
	return p
}

// Done is the summary line after a run that changed (or under dryRun, would
// have changed) the machine.
func Done(dryRun, shellChanged bool) string {
	switch {
	case dryRun:
		return "Nothing changed (dry run)."
	case shellChanged:
		return "Done. Open a new terminal to pick up shell changes."
	}
	return "Done."
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots apply", flag.ContinueOnError)
	var opts Options
	fs.BoolVar(&opts.DryRun, "dry-run", false, "print what would change and what is left alone, and change nothing")
	fs.BoolVar(&opts.Verbose, "v", false, "name every file; with --dry-run, also show each file's changes")
	force := fs.Bool("force", false, "apply the named targets even if something else is there: dots apply --force <path>...")
	fs.BoolVar(&opts.PublicOnly, "public-only", false, "apply only the public repo")
	fs.BoolVar(&opts.PrivateOnly, "private-only", false, "apply only the private repo")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: dots apply [--dry-run] [-v] [--public-only | --private-only] [--force <path>...]")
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
	p := ui.New(os.Stdout)
	p.Verbose = opts.Verbose
	opts.UI = p
	res, err := Run(cfg, opts)
	if err != nil {
		p.Summary("")
		fmt.Fprintln(os.Stderr, "dots apply:", err)
		return 1
	}
	p.Summary(Done(opts.DryRun, res.ShellChanged))
	return 0
}

// Run applies the sources per opts in two passes: every source's files
// (public, then private), then every source's run_ scripts. A script may read
// files from either source (20-mise.sh runs mise install, which reads the
// private mise conf.d too), so it runs only once all the files are current. A
// missing private clone is reported, not an error. On a corp machine it
// re-links the corp files instead. It prints a Files group (and, under
// DryRun, a Setup group naming the scripts); the scripts print their own.
func Run(cfg config.Config, opts Options) (Result, error) {
	p := opts.printer()
	if cfg.Profile == "corp" {
		if opts.PrivateOnly {
			p.Group("Files")
			p.Info("dotfiles-private isn't used on a corp machine")
			return Result{}, nil
		}
		return Corp(cfg, opts.DryRun, forceSet(opts.Force), p)
	}
	force := forceSet(opts.Force)
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	files := Files{DryRun: opts.DryRun, Verbose: opts.Verbose}
	for _, repo := range cfg.Repos() {
		if (repo.Private && opts.PublicOnly) || (!repo.Private && opts.PrivateOnly) {
			continue
		}
		c := NewChezmoi(cfg, repo, opts.Yes)
		if repo.Private {
			if _, err := os.Stat(repo.Dir); os.IsNotExist(err) {
				files.NotCloned = append(files.NotCloned, repo.Name)
				continue
			}
		}
		if err := c.Ready(); err != nil {
			files.Fail(repo.Name, err)
			continue
		}
		a, err := ApplyFiles(c, repos, force, opts.DryRun)
		if err != nil {
			files.Fail(repo.Name, err)
			continue
		}
		files.Applied = append(files.Applied, a)
	}
	files.Print(p)
	failed := files.Failed
	failed = append(failed, RunScripts(p, files.Applied, opts.DryRun)...)
	res := Result{ShellChanged: files.ShellChanged()}
	if len(failed) > 0 {
		return res, fmt.Errorf("failed for %s", strings.Join(failed, ", "))
	}
	return res, nil
}

// Applied is a source whose files ApplyFiles applied (or, under a dry run,
// would apply); RunScripts runs the scripts its plan holds.
type Applied struct {
	C       Chezmoi
	Plan    *Plan
	Updated []string // targets written, or under a dry run that would be
}

// ApplyFiles makes the safe plan for one source and applies its files,
// folders, links and modify_ targets, leaving its run_ scripts for
// RunScripts. Under dryRun it changes nothing. It prints nothing: Files
// reports what it did.
func ApplyFiles(c Chezmoi, repos fsx.Repos, force map[string]bool, dryRun bool) (Applied, error) {
	plan, err := MakePlan(c, repos, force)
	if err != nil {
		return Applied{}, err
	}
	a := Applied{C: c, Plan: plan, Updated: plan.Targets(KindEntry, KindModify)}
	if dryRun || len(a.Updated) == 0 {
		return a, nil
	}
	if err := ApplyTargets(c, a.Updated...); err != nil {
		return Applied{C: c, Plan: plan}, err
	}
	return a, nil
}

// Diff is chezmoi's diff of the files a dry run would update.
func (a Applied) Diff() (string, error) {
	var entries []string
	for _, s := range a.Plan.Steps {
		if s.Kind == KindEntry {
			entries = append(entries, s.Target)
		}
	}
	if len(entries) == 0 {
		return "", nil
	}
	return a.C.Output(append([]string{"diff", "--no-pager", "--recursive=false"}, entries...)...)
}

// Files collects the file pass over every source, for one Files group.
type Files struct {
	DryRun    bool
	Verbose   bool // name every file, and under DryRun show the diff
	Applied   []Applied
	NotCloned []string // sources skipped because they aren't cloned
	Notes     []string // more lines that need no action
	Failed    []string // sources whose files couldn't be applied
	errs      []error
}

// Fail records a source whose files couldn't be applied.
func (f *Files) Fail(name string, err error) {
	f.Failed = append(f.Failed, name)
	f.errs = append(f.errs, err)
}

// Updated lists every target written (or that would be), collapsed,
// leaving out a folder made only to hold other targets in the list.
func (f *Files) Updated() []string {
	var all []string
	for _, a := range f.Applied {
		all = append(all, a.Updated...)
	}
	var u []string
	for _, t := range all {
		holds := false
		for _, o := range all {
			holds = holds || strings.HasPrefix(o, t+string(filepath.Separator))
		}
		if !holds {
			u = append(u, config.Collapse(t))
		}
	}
	return u
}

// ShellChanged reports whether a shell startup file was written.
func (f *Files) ShellChanged() bool {
	if f.DryRun {
		return false
	}
	for _, a := range f.Applied {
		for _, t := range a.Updated {
			if IsShellFile(t) {
				return true
			}
		}
	}
	return false
}

// Print prints the Files group: what was updated, each target left alone
// with its fix, and each source that failed.
func (f *Files) Print(p *ui.Printer) {
	p.Group("Files")
	updated := f.Updated()
	max := 4
	if f.Verbose {
		max = len(updated)
	}
	skips, hidden := 0, 0
	for _, a := range f.Applied {
		skips += len(a.Plan.Skips)
		hidden += len(a.Plan.Hidden)
	}
	switch {
	case len(updated) > 0 && f.DryRun:
		p.Info("would update %d: %s", len(updated), ui.List(updated, max))
	case len(updated) > 0:
		p.OK("%d updated: %s", len(updated), ui.List(updated, max))
	case skips == 0 && len(f.Failed) == 0 && len(f.Notes) == 0:
		p.OK("up to date")
	}
	if f.DryRun && f.Verbose {
		for _, a := range f.Applied {
			diff, err := a.Diff()
			if err != nil {
				p.Fail("can't show the changes from %s", a.C.Repo.Name)
				p.Detail("%v", err)
				continue
			}
			for _, l := range strings.Split(diff, "\n") {
				if l != "" {
					p.Detail("%s", l)
				}
			}
		}
	}
	for _, a := range f.Applied {
		for _, t := range a.Plan.Skips {
			s := a.Plan.SkipFor(t)
			if s.Fix == "" {
				p.Info("%s", s.Text)
				continue
			}
			p.Warn("%s", s.Text)
			p.Fix("%s", s.Fix)
		}
	}
	if hidden > 0 {
		p.Info("%d more %s inside the folders above", hidden, plural(hidden, "file"))
	}
	for _, name := range f.NotCloned {
		p.Info("%s isn't cloned, so its files are skipped (dots init adds it)", name)
	}
	for _, n := range f.Notes {
		p.Info("%s", n)
	}
	for i, name := range f.Failed {
		p.Fail("couldn't update the files from %s", name)
		for _, l := range strings.Split(f.errs[i].Error(), "\n") {
			p.Detail("%s", l)
		}
	}
}

// RunScripts runs the run_ scripts in each source's plan, after every
// source's files. The scripts print their own lines; a source whose scripts
// fail gets a Setup line. Under dryRun it names the scripts instead. It
// returns the sources whose scripts failed.
func RunScripts(p *ui.Printer, applied []Applied, dryRun bool) (failed []string) {
	if dryRun {
		var names []string
		for _, a := range applied {
			for _, t := range a.Plan.Targets(KindScript) {
				names = append(names, StepName(t))
			}
		}
		if len(names) > 0 {
			p.Group("Setup")
			p.Info("would run %d setup %s: %s", len(names), plural(len(names), "step"), ui.List(names, 6))
		}
		return nil
	}
	for _, a := range applied {
		scripts := a.Plan.Targets(KindScript)
		if len(scripts) == 0 {
			continue
		}
		if err := ApplyTargets(a.C, scripts...); err != nil {
			p.Group("Setup")
			p.Fail("a setup step from %s failed (its output is above)", a.C.Repo.Name)
			p.Fix("dots apply")
			failed = append(failed, a.C.Repo.Name)
		}
	}
	return failed
}

// stepNames are friendlier names for some setup scripts.
var stepNames = map[string]string{"mise": "tools", "macos": "macOS settings", "claude": "Claude", "skills-disabled": "skills", "identities": "git keys"}

// StepName is a setup script's name for people: ~/20-mise.sh is "tools",
// ~/10-packages.sh "packages".
func StepName(target string) string {
	n := strings.TrimSuffix(filepath.Base(target), ".sh")
	if i := strings.IndexByte(n, '-'); i > 0 && strings.Trim(n[:i], "0123456789") == "" {
		n = n[i+1:]
	}
	if s, ok := stepNames[n]; ok {
		return s
	}
	return strings.ReplaceAll(n, "-", " ")
}

// IsShellFile reports whether target is a zsh startup file or one of the
// files ~/.zshrc sources, so changing it needs a new terminal.
func IsShellFile(target string) bool {
	home := config.Home()
	rel, err := filepath.Rel(home, target)
	if err != nil {
		return false
	}
	switch rel {
	case ".zshrc", ".zshenv", ".zprofile", ".zlogin":
		return true
	}
	return strings.HasPrefix(rel, filepath.Join(".config", "zsh")+string(filepath.Separator))
}

// ApplyTargets has chezmoi apply exactly the named targets, replacing
// whatever is there: chezmoi apply --force --recursive=false <targets...>.
// Callers decide first that each target is safe (or forced).
func ApplyTargets(c Chezmoi, targets ...string) error {
	return c.Stream(append([]string{"apply", "--force", "--recursive=false"}, targets...)...)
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
