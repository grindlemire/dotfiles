// Package check implements `dots check`: the leak check (the private denylist
// against the public repo), a secret scan (both repos) and the placement
// check (both repos). See ../../CONTRACT.md, "Leak check and placement".
package check

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

const usage = `usage: dots check [--staged | --range A..B | --all] [--repo public|private] [-v]

Checks the staged changes (default), a revision range (CI) or the whole
working tree of the repo you are in:
  leak check    added lines and paths against <private_dir>/denylist (public repo only)
  secret scan   gitleaks if installed, else built-in patterns; a line holding
                dots:allow-secret is skipped
  placement     chezmoi names and templates under home/, allowed places outside
                it, and no target managed by both repos
-v also says how each template was checked. Exits 1 when a check fails.
`

// Options says what to check. Repo, Root and Out are required.
type Options struct {
	Config config.Config
	Repo   string    // "public" or "private"
	Root   string    // the repo's toplevel
	Other  string    // the other repo's working tree ("" means from Config)
	Mode   string    // "staged" (default), "range", "all" or "files"
	Range  string    // for Mode "range": A..B
	Files  []string  // for Mode "files": paths relative to Root
	Out    io.Writer // report
	// Verbose adds how the template check ran.
	Verbose bool
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots check", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	staged := fs.Bool("staged", false, "")
	rng := fs.String("range", "", "")
	all := fs.Bool("all", false, "")
	repo := fs.String("repo", "", "")
	verbose := fs.Bool("v", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(usage)
			return 0
		}
		fmt.Fprintf(os.Stderr, "dots check: %v\n%s", err, usage)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "dots check: unexpected argument %q\n%s", fs.Arg(0), usage)
		return 2
	}
	modes := 0
	for _, b := range []bool{*staged, *rng != "", *all} {
		if b {
			modes++
		}
	}
	if modes > 1 {
		fmt.Fprintf(os.Stderr, "dots check: --staged, --range and --all don't mix\n%s", usage)
		return 2
	}
	if *repo != "" && *repo != "public" && *repo != "private" {
		fmt.Fprintf(os.Stderr, "dots check: --repo must be public or private\n")
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dots check: %v\n", err)
		return 1
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dots check: %v\n", err)
		return 1
	}
	name, root, err := DetectRepo(cfg, cwd, *repo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dots check: %v\n", err)
		return 2
	}
	opts := Options{Config: cfg, Repo: name, Root: root, Mode: "staged", Out: os.Stdout, Verbose: *verbose}
	switch {
	case *rng != "":
		opts.Mode, opts.Range = "range", *rng
	case *all:
		opts.Mode = "all"
	}
	ok, err := Run(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dots check: %v\n", err)
		return 1
	}
	if !ok {
		return 1
	}
	return 0
}

// DetectRepo works out which repo dir is in: its git toplevel (or, for a
// worktree, its main clone) compared with the config's public_dir and
// private_dir, symlinks resolved. A non-empty want ("public"/"private")
// skips the comparison.
func DetectRepo(cfg config.Config, dir, want string) (name, root string, err error) {
	top, topErr := Toplevel(dir)
	if want != "" {
		if topErr == nil {
			return want, top, nil
		}
		if want == "public" {
			return want, resolve(cfg.PublicDir), nil
		}
		return want, resolve(cfg.PrivateDir), nil
	}
	if topErr != nil {
		return "", "", fmt.Errorf("run it inside one of the dotfiles repos, or name one with --repo public or --repo private")
	}
	pub, priv := resolve(cfg.PublicDir), resolve(cfg.PrivateDir)
	switch top {
	case pub:
		return "public", top, nil
	case priv:
		return "private", top, nil
	}
	if cd, err := commonDir(dir); err == nil {
		switch cd {
		case filepath.Join(pub, ".git"):
			return "public", top, nil
		case filepath.Join(priv, ".git"):
			return "private", top, nil
		}
	}
	return "", "", fmt.Errorf("%s is neither public_dir (%s) nor private_dir (%s) from %s; pass --repo public|private",
		top, cfg.PublicDir, cfg.PrivateDir, config.Path())
}

// Files checks whole files in a repo (paths relative to root), as `dots add`
// needs for files it just placed. It returns whether every check passed.
func Files(cfg config.Config, repo, root string, files []string, out io.Writer) (bool, error) {
	return Run(Options{Config: cfg, Repo: repo, Root: root, Mode: "files", Files: files, Out: out})
}

// Run runs the checks and prints the report. It returns whether every check
// passed; err is for failures to run at all.
func Run(o Options) (bool, error) {
	if o.Mode == "" {
		o.Mode = "staged"
	}
	w := o.Out
	if w == nil {
		w = io.Discard
	}
	root := resolve(o.Root)

	var cs *changeSet
	var err error
	scope := "%d staged %s" // the files checked, for the report
	switch o.Mode {
	case "staged":
		cs, err = diffChanges(root, "")
	case "range":
		cs, err = diffChanges(root, o.Range)
		scope = "%d %s in " + strings.ReplaceAll(o.Range, "%", "%%")
	case "all":
		var files []string
		files, err = worktreeFiles(root)
		if err == nil {
			cs, err = wholeFiles(root, "all", files)
		}
		scope = "%d %s in the working tree"
	case "files":
		cs, err = wholeFiles(root, "files", o.Files)
		scope = "%d new %s"
	default:
		return false, fmt.Errorf("unknown mode %q", o.Mode)
	}
	if err != nil {
		return false, err
	}
	noun := "files"
	if len(cs.files) == 1 {
		noun = "file"
	}
	files := fmt.Sprintf(scope, len(cs.files), noun)

	tmp, err := os.MkdirTemp("", "dots-check-")
	if err != nil {
		return false, err
	}
	defer os.RemoveAll(tmp)

	p := ui.New(w)
	p.Verbose = o.Verbose

	// leak check
	p.Group("Leaks")
	if o.Repo != "public" {
		p.Info("not checked in the private repo")
	} else {
		list := filepath.Join(o.Config.PrivateDir, "denylist")
		terms, err := LoadDenylist(list)
		switch {
		case errors.Is(err, os.ErrNotExist):
			p.Info("skipped: no denylist (the private repo isn't here)")
		case err != nil && len(terms) == 0:
			return false, err
		default:
			if err != nil {
				// some lines don't compile: say so, check with the rest, fail
				p.Fail("some denylist lines don't compile")
				for _, l := range strings.Split(err.Error(), "\n") {
					p.Detail("%s", l)
				}
			}
			hits := leakCheck(terms, cs)
			for _, h := range hits {
				if h.Line > 0 {
					p.Fail("%s:%d matches /%s/ (denylist line %d): %s", h.File, h.Line, h.Term.Pattern, h.Term.Line, truncate(strings.TrimSpace(h.Text), 200))
				} else {
					p.Fail("%s: the path matches /%s/ (denylist line %d)", h.File, h.Term.Pattern, h.Term.Line)
				}
			}
			switch {
			case len(hits) > 0:
				p.Fix("move it to the private repo, or fix the denylist if it's a false match")
			case err == nil:
				p.OK("nothing private")
			}
		}
	}

	// secret scan
	p.Group("Secrets")
	var hits []secretHit
	if bin, err := exec.LookPath("gitleaks"); err == nil {
		hits, err = gitleaksScan(bin, tmp, cs)
		if err != nil {
			p.Info("gitleaks failed, so the built-in patterns ran instead")
			p.Detail("%v", err)
			hits = builtinSecretScan(cs)
		}
	} else {
		hits = builtinSecretScan(cs)
	}
	for _, h := range hits {
		p.Fail("%s:%d: %s: %s", h.File, h.Line, h.Rule, h.Match)
	}
	if len(hits) > 0 {
		p.Fix("keep it in 1Password, never in git; a false match: add %s to the line", AllowSecretMarker)
	} else {
		p.OK("none found")
	}

	// placement
	p.Group("Placement")
	pl, notes, err := placement(o, cs, tmp)
	if err != nil {
		return false, err
	}
	for _, pr := range pl {
		msg := strings.Split(pr.Msg, "\n")
		p.Fail("%s: %s", pr.File, msg[0])
		for _, l := range msg[1:] {
			p.Detail("%s", l)
		}
	}
	if len(pl) == 0 {
		p.OK("every file in its place")
	}
	for _, n := range notes {
		if n.verbose && !o.Verbose {
			continue
		}
		p.Info("%s", n.text)
	}

	_, fails := p.Problems()
	p.Summary(fmt.Sprintf("%s repo, %s: nothing to fix", o.Repo, files))
	return fails == 0, nil
}

// note is a line about how the placement check ran; verbose ones print only
// with -v.
type note struct {
	text    string
	verbose bool
}

// placement runs the name, place, template and overlap checks.
func placement(o Options, cs *changeSet, tmp string) ([]placementProblem, []note, error) {
	var notes []note
	allowed := publicAllowed
	if o.Repo == "private" {
		extra, err := extraAllowed(resolve(o.Root))
		if err != nil {
			return nil, nil, err
		}
		allowed = append(append([]string{}, privateAllowed...), extra...)
	}
	probs := namesCheck(cs.files, allowed)

	// templates
	chezmoi, _ := exec.LookPath("chezmoi")
	tc := &tmplChecker{chezmoi: chezmoi, cs: cs, tmp: tmp}
	byHow := map[string]int{}
	reasons := map[string]bool{}
	for _, f := range cs.files {
		rel, ok := underRoot(f.path)
		if !ok {
			continue
		}
		e := Translate(rel, false)
		if !e.Template {
			continue
		}
		r := tc.check(f.path, e)
		byHow[r.How]++
		if r.Reason != "" {
			reasons[r.Reason] = true
		}
		if r.Err != "" {
			probs = append(probs, placementProblem{f.path, "template doesn't " + map[string]string{"chezmoi": "render", "parse": "parse"}[r.How] + ": " + r.Err})
		}
	}
	if n := byHow["chezmoi"] + byHow["parse"]; n > 0 {
		var how []string
		if c := byHow["chezmoi"]; c > 0 {
			how = append(how, fmt.Sprintf("%d rendered with chezmoi execute-template", c))
		}
		if c := byHow["parse"]; c > 0 {
			rs := make([]string, 0, len(reasons))
			for r := range reasons {
				rs = append(rs, r)
			}
			sort.Strings(rs)
			how = append(how, fmt.Sprintf("%d only parsed with text/template (%s)", c, strings.Join(rs, "; ")))
		}
		notes = append(notes, note{"templates: " + strings.Join(how, ", "), true})
	}

	// overlap with the other repo
	otherName, otherDir := "private", o.Config.PrivateDir
	if o.Repo == "private" {
		otherName, otherDir = "public", o.Config.PublicDir
	}
	if o.Other != "" {
		otherDir = o.Other
	}
	otherDir = resolve(otherDir)
	if fi, err := os.Stat(filepath.Join(otherDir, SourceRoot)); err != nil || !fi.IsDir() {
		if _, err := os.Stat(otherDir); err != nil {
			notes = append(notes, note{fmt.Sprintf("not compared with the %s repo: it isn't cloned here", otherName), false})
		} else {
			notes = append(notes, note{fmt.Sprintf("not compared with the %s repo: it has no %s/ yet", otherName, SourceRoot), false})
		}
		return probs, notes, nil
	}
	if otherDir == resolve(o.Root) {
		notes = append(notes, note{"not compared with the " + otherName + " repo: both repos are the same folder", false})
		return probs, notes, nil
	}
	thisFiles, err := cs.tree()
	if err != nil {
		return nil, nil, err
	}
	otherFiles, err := worktreeFiles(otherDir)
	if err != nil {
		return nil, nil, err
	}
	var restrict map[string]bool
	if o.Mode != "all" {
		restrict = map[string]bool{}
		for _, f := range cs.files {
			if rel, ok := underRoot(f.path); ok {
				restrict[rel] = true
			}
		}
	}
	probs = append(probs, overlapCheck(sourceEntries(thisFiles), sourceEntries(otherFiles), otherName, restrict)...)
	return probs, notes, nil
}
