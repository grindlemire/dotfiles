// Package adopt implements `dots adopt`: take over a managed target that the
// safe apply skips because it is the user's own file, keeping what it says.
// Its contents move to a machine-local file the managed config includes, a
// copy stays at <path>.before-dots, and the managed file takes its place.
// See "Safe apply" in ../../CONTRACT.md.
package adopt

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// Refusal is a path adopt won't take over. Nothing was changed.
type Refusal struct{ msg string }

func (r *Refusal) Error() string { return r.msg }

func refuse(format string, a ...any) error {
	return &Refusal{fmt.Sprintf(format, a...)}
}

// IsRefusal reports whether err is a Refusal.
func IsRefusal(err error) bool {
	var r *Refusal
	return errors.As(err, &r)
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	var paths []string
	dryRun := false
	for _, a := range args {
		switch a {
		case "--dry-run", "-dry-run":
			dryRun = true
		case "-h", "-help", "--help":
			usage(os.Stdout)
			return 0
		default:
			if strings.HasPrefix(a, "-") {
				fmt.Fprintf(os.Stderr, "dots adopt: unknown flag %s\n", a)
				usage(os.Stderr)
				return 2
			}
			paths = append(paths, a)
		}
	}
	if len(paths) == 0 {
		usage(os.Stderr)
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots adopt:", err)
		return 1
	}
	p := ui.New(os.Stdout)
	if err := Run(cfg, paths, dryRun, p); err != nil {
		p.Summary("")
		fmt.Fprintln(os.Stderr, "dots adopt:", err)
		return 1
	}
	p.Summary(apply.Done(dryRun, false))
	return 0
}

func usage(w io.Writer) {
	fmt.Fprintln(w, "usage: dots adopt [--dry-run] <path>...")
	fmt.Fprintln(w, "\nTakes over a file dots skips because it was here first, keeping its settings:")
	for _, t := range apply.AdoptableTargets() {
		a, _ := apply.AdoptableFor(t)
		fmt.Fprintf(w, "  %s -> %s\n", config.Collapse(a.Target), config.Collapse(a.Local))
	}
	fmt.Fprintln(w, "A copy stays at <path>.before-dots.")
}

// source is one chezmoi source and its safe-apply plan.
type source struct {
	c    apply.Chezmoi
	plan *apply.Plan
}

// Run adopts each path, reporting every refusal and failure in an Adopt
// group; it returns an error when any path wasn't adopted.
func Run(cfg config.Config, paths []string, dryRun bool, p *ui.Printer) error {
	if cfg.Profile == "corp" {
		return fmt.Errorf("adopt needs chezmoi, which a corp machine doesn't use; dots apply --force <path> moves a file to <path>.before-dots and links dots' copy")
	}
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	var sources []source
	var loadErr error
	loaded := false
	// load makes each source's plan once. Only the public source must be
	// ready: the table's targets are public, and a private clone that isn't
	// set up yet shouldn't stop them.
	load := func() error {
		if loaded {
			return loadErr
		}
		loaded = true
		for _, repo := range cfg.Repos() {
			c := apply.NewChezmoi(cfg, repo, false)
			if err := c.Ready(); err != nil {
				if repo.Private {
					continue
				}
				loadErr = fmt.Errorf("%s: %w", repo.Name, err)
				return loadErr
			}
			plan, err := apply.MakePlan(c, repos, nil)
			if err != nil {
				loadErr = fmt.Errorf("%s: %w", repo.Name, err)
				return loadErr
			}
			sources = append(sources, source{c, plan})
		}
		return nil
	}
	failed := 0
	p.Group("Adopt")
	for _, path := range paths {
		target := absTarget(path)
		err := func() error {
			a, ok := apply.AdoptableFor(target)
			if !ok {
				return unknown(target)
			}
			if err := load(); err != nil {
				return err
			}
			src, err := find(sources, a)
			if err != nil {
				return err
			}
			return Target(src.c, src.plan, a, dryRun, p)
		}()
		if err != nil {
			Report(p, err)
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d path(s) not adopted", failed, len(paths))
	}
	return nil
}

func unknown(target string) error {
	var known []string
	for _, t := range apply.AdoptableTargets() {
		known = append(known, config.Collapse(t))
	}
	p := config.Collapse(target)
	return refuse("%s: adopt only knows %s (their contents move to a local file the managed config includes); "+
		"dots apply --force %s replaces a file outright, without keeping a copy",
		p, strings.Join(known, " and "), p)
}

// find returns the source whose plan skips a.Target as the user's own file,
// or a Refusal saying why there is nothing to adopt.
func find(sources []source, a apply.Adoptable) (source, error) {
	p := config.Collapse(a.Target)
	fi, err := os.Lstat(a.Target)
	switch {
	case os.IsNotExist(err):
		return source{}, refuse("%s doesn't exist; dots apply creates it", p)
	case err != nil:
		return source{}, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return source{}, refuse("%s is a link, not a file; adopt only takes over a regular file (dots apply --force %s replaces the link)", p, p)
	case !fi.Mode().IsRegular():
		return source{}, refuse("%s isn't a regular file; adopt only takes over a regular file", p)
	}
	for _, s := range sources {
		if contains(s.plan.Hidden, a.Target) {
			return source{}, refuse("%s is inside a folder dots skips; deal with that folder first", p)
		}
		if contains(s.plan.Skips, a.Target) {
			return s, nil
		}
	}
	return source{}, refuse("%s isn't skipped: dots already manages it, or can replace it safely (dots apply); nothing to adopt", p)
}

// Candidates are the targets in plan that dots adopt could take over: the
// table's targets that the plan skips and that are regular files.
func Candidates(plan *apply.Plan) []apply.Adoptable {
	var c []apply.Adoptable
	for _, t := range plan.Skips {
		if a, ok := apply.AdoptableFor(t); ok && apply.IsRegular(t) {
			c = append(c, a)
		}
	}
	return c
}

// Report prints why a target wasn't adopted: a refusal needs a look, any
// other error is a failure.
func Report(p *ui.Printer, err error) {
	if IsRefusal(err) {
		p.Warn("not adopted: %v", err)
		return
	}
	p.Fail("not adopted: %v", err)
}

// Target adopts one target that plan (from c's source) skips. The steps keep
// the original readable at its path until chezmoi has put the managed file
// there:
//
//  1. copy the original to <target>.before-dots;
//  2. copy it to the local file (its folder made if missing);
//  3. chezmoi apply --force --recursive=false <target> (and any target held
//     back because this one was skipped, such as ~/.gitconfig, which keeps
//     git config --global writes from replacing the managed link).
//
// If a step fails, what adopt made is removed again; if chezmoi fails, the
// original is first written back to the target and checked. Nothing is
// overwritten: both copies are created exclusively.
func Target(c apply.Chezmoi, plan *apply.Plan, a apply.Adoptable, dryRun bool, out *ui.Printer) error {
	p := config.Collapse(a.Target)
	local := config.Collapse(a.Local)
	backup := a.Target + ".before-dots"
	if _, err := os.Lstat(a.Local); err == nil {
		return refuse("%s already exists; merge %s into it by hand or move it aside, then run dots adopt %s again", local, p, p)
	}
	if _, err := os.Lstat(backup); err == nil {
		return refuse("%s already exists; move it somewhere else first", config.Collapse(backup))
	}
	fi, err := os.Lstat(a.Target)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return refuse("%s isn't a regular file; adopt only takes over a regular file", p)
	}
	data, err := os.ReadFile(a.Target)
	if err != nil {
		return err
	}
	perm := fi.Mode().Perm()
	localMode := a.LocalMode
	if localMode == 0 {
		localMode = perm
	}
	var deps []string
	for dep, on := range plan.Blocked {
		if _, err := os.Lstat(dep); on == a.Target && os.IsNotExist(err) {
			deps = append(deps, dep)
		}
	}
	if dryRun {
		out.Info("would adopt %s:", p)
		out.Detail("copy it to %s", config.Collapse(backup))
		out.Detail("move its contents to %s (mode %04o): %s", local, localMode, a.How)
		out.Detail("put the managed file from %s in its place", c.Repo.Name)
		for _, d := range deps {
			out.Detail("create %s", config.Collapse(d))
		}
		return nil
	}

	var made []string // what to remove again if a later step fails, newest last
	undo := func() {
		for i := len(made) - 1; i >= 0; i-- {
			os.Remove(made[i]) // a folder only goes if still empty
		}
	}
	if err := writeNew(backup, data, perm); err != nil {
		return err
	}
	made = append(made, backup)
	dir := filepath.Dir(a.Local)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		if err := os.Mkdir(dir, a.DirMode); err != nil {
			undo()
			return err
		}
		made = append(made, dir)
		if err := os.Chmod(dir, a.DirMode); err != nil { // the umask may have narrowed it
			undo()
			return err
		}
	}
	if err := writeNew(a.Local, data, localMode); err != nil {
		undo()
		return err
	}
	made = append(made, a.Local)

	err = apply.ApplyTargets(c, append([]string{a.Target}, deps...)...)
	if err == nil {
		if _, serr := os.Lstat(a.Target); serr != nil {
			err = fmt.Errorf("chezmoi left nothing at %s", p)
		}
	}
	if err != nil {
		if rerr := restore(a.Target, data, perm); rerr != nil {
			return fmt.Errorf("applying %s failed (%v), and putting the original back failed too (%v); "+
				"its contents are in %s and %s", p, err, rerr, config.Collapse(backup), local)
		}
		undo()
		return fmt.Errorf("applying %s failed, so it was put back as it was: %w", p, err)
	}
	out.OK("adopted %s", p)
	out.Detail("its contents are now in %s: %s", local, a.How)
	out.Detail("the original is kept at %s", config.Collapse(backup))
	out.Detail("the managed file from %s took its place", c.Repo.Name)
	for _, d := range deps {
		out.Detail("created %s", config.Collapse(d))
	}
	return nil
}

// writeNew creates path with data and mode, failing if it exists. A partial
// file is removed.
func writeNew(path string, data []byte, mode fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode) // the umask may have narrowed it
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// restore puts data back at target, replacing whatever chezmoi left there
// (a link is replaced, not followed), and checks it reads back the same.
func restore(target string, data []byte, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".dots-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return err
	}
	got, err := os.ReadFile(target)
	if err != nil {
		return err
	}
	if string(got) != string(data) {
		return fmt.Errorf("%s doesn't read back as the original", config.Collapse(target))
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func absTarget(p string) string {
	p = config.Expand(p)
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}
