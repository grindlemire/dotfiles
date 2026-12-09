// Package add implements `dots add <path>`: start managing a file from $HOME
// in the public or private repo. See ../../CONTRACT.md.
package add

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/check"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

const usage = `usage: dots add <path> [--public | --private] [--dry-run]

Copies a file or folder from $HOME into the public or private repo with
chezmoi, runs dots check on the copy, turns the original into a symlink into
the repo (only once the check passes and the copy is byte-identical), and
offers to open a review. When the check fails the copy is removed and the
original is left as it was.
`

// rule is the one-line reminder shown with the question.
const rule = "Anything that identifies a client, employer, host or private tool is private. If unsure, private."

// Runner runs a program in dir and returns its standard output; a failure's
// error carries its standard error.
type Runner func(dir, name string, args ...string) ([]byte, error)

func execRunner(dir, name string, args ...string) ([]byte, error) {
	return runCmd(dir, name, args...)
}

func runCmd(dir, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%v: %s", err, msg)
		}
	}
	return out, err
}

// Env is everything dots add touches outside its arguments, so tests can
// replace it.
type Env struct {
	Config   config.Config
	Home     string
	Cwd      string
	In       io.Reader
	Out      io.Writer
	Run      Runner
	LookPath func(string) (string, error)
	// Check runs dots check on files in a repo (check.Files by default).
	Check func(cfg config.Config, repo, root string, files []string, out io.Writer) (bool, error)
}

// Options are the parsed command-line arguments.
type Options struct {
	Path   string
	Where  string // "public", "private" or "" (ask)
	DryRun bool
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	opts, err := parseArgs(args)
	if errors.Is(err, errHelp) {
		fmt.Print(usage)
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "dots add: %v\n%s", err, usage)
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dots add: %v\n", err)
		return 1
	}
	cwd, _ := os.Getwd()
	env := Env{
		Config: cfg, Home: config.Home(), Cwd: cwd, In: os.Stdin, Out: os.Stdout,
		Run: execRunner, LookPath: lookPath, Check: check.Files,
	}
	if err := Add(env, opts); err != nil {
		fmt.Fprintf(os.Stderr, "dots add: %v\n", err)
		return 1
	}
	return 0
}

// lookPath is exec.LookPath, except that gs is GitStack's gs only: on Linux
// gs is often Ghostscript.
func lookPath(name string) (string, error) {
	if name == "gs" {
		if p, ok := run.GitStack(); ok {
			return p, nil
		}
		return "", exec.ErrNotFound
	}
	return exec.LookPath(name)
}

var errHelp = errors.New("help")

func parseArgs(args []string) (Options, error) {
	var o Options
	for _, a := range args {
		switch a {
		case "-h", "--help", "-help":
			return o, errHelp
		case "--public", "-public":
			if o.Where == "private" {
				return o, errors.New("--public and --private don't mix")
			}
			o.Where = "public"
		case "--private", "-private":
			if o.Where == "public" {
				return o, errors.New("--public and --private don't mix")
			}
			o.Where = "private"
		case "--dry-run", "-dry-run", "-n":
			o.DryRun = true
		default:
			if strings.HasPrefix(a, "-") {
				return o, fmt.Errorf("unknown flag %s", a)
			}
			if o.Path != "" {
				return o, errors.New("one path at a time")
			}
			o.Path = a
		}
	}
	if o.Path == "" {
		return o, errors.New("which path?")
	}
	return o, nil
}

// repo is one of the two chezmoi sources.
type repo struct {
	name string // public or private
	dir  string // clone, symlinks resolved
	args []string
}

func repos(cfg config.Config) (pub, priv repo) {
	// chezmoi --source <repo> --config <cfg> [--persistent-state <state>], per
	// the contract; each repo's .chezmoiroot points chezmoi at home/
	pub = repo{"public", resolve(cfg.PublicDir), []string{"--source", resolve(cfg.PublicDir), "--config", config.PublicChezmoiConfig()}}
	priv = repo{"private", resolve(cfg.PrivateDir), []string{"--source", resolve(cfg.PrivateDir), "--config", config.PrivateChezmoiConfig(),
		"--persistent-state", config.PrivateChezmoiState()}}
	return pub, priv
}

func resolve(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// Add runs `dots add`.
func Add(env Env, o Options) error {
	in := bufio.NewReader(env.In)
	w := env.Out
	p := ui.New(w)
	home := filepath.Clean(env.Home)

	// the target: inside $HOME, present, not in either repo
	target := o.Path
	if target == "~" || strings.HasPrefix(target, "~/") {
		target = filepath.Join(home, strings.TrimPrefix(target, "~"))
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(env.Cwd, target)
	}
	target = filepath.Clean(target)
	rel, err := filepath.Rel(home, target)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%s isn't inside your home folder (%s)", target, home)
	}
	fi, err := os.Lstat(target)
	if err != nil {
		return fmt.Errorf("%s: %w", target, err)
	}
	pub, priv := repos(env.Config)
	for _, r := range []repo{pub, priv} {
		if within(resolve(target), r.dir) {
			return fmt.Errorf("%s is inside the %s repo; edit it there", target, r.name)
		}
	}
	tilde := "~/" + filepath.ToSlash(rel)

	// already managed?
	chezmoi, chezmoiErr := env.LookPath("chezmoi")
	if chezmoiErr != nil {
		p.Group("Add")
		p.Info("dots isn't set up here yet, so only the repos' files show what's already managed")
	}
	for _, r := range []repo{pub, priv} {
		if !exists(filepath.Join(r.dir, check.SourceRoot)) {
			continue
		}
		managed, err := managedTargets(env, chezmoi, r)
		if err != nil {
			return fmt.Errorf("listing what the %s repo manages: %w", r.name, err)
		}
		var hits []string
		for _, m := range managed {
			if m == target || within(m, target) {
				hits = append(hits, m)
			}
		}
		if len(hits) > 0 {
			sort.Strings(hits)
			return fmt.Errorf("%s is already managed by the %s repo (%s)", tilde, r.name, strings.Join(hits, ", "))
		}
	}

	// public or private?
	where := o.Where
	if where == "" {
		where, err = ask(in, w)
		if err != nil {
			return err
		}
	}
	r := pub
	if where == "private" {
		r = priv
	}
	if !exists(r.dir) {
		return fmt.Errorf("the %s repo isn't cloned at %s", r.name, r.dir)
	}
	addCmd := append(append([]string{}, r.args...), "add", target)
	applyCmd := append(append([]string{}, r.args...), "apply", "--force", target)

	if o.DryRun {
		p.Group("Add")
		p.Info("dry run: would add %s to the %s repo:", tilde, r.name)
		p.Detail("copy it into the repo")
		if where == "private" {
			p.Detail("then ask for new denylist terms and run dots check on the copy (a failure removes it)")
		} else {
			p.Detail("then run dots check on the copy (a failure removes it)")
		}
		p.Detail("then, if the check passes and the copy matches %s byte for byte, link %s to it", tilde, tilde)
		p.Detail("then offer a review")
		return nil
	}
	if chezmoiErr != nil {
		return errors.New("chezmoi isn't installed yet\n  fix: dots init")
	}

	// place it: copy into the repo, check the copy, and only then turn the
	// original into a link, so a failed check leaves the original as it was
	before, err := snapshot(filepath.Join(r.dir, check.SourceRoot))
	if err != nil {
		return err
	}
	if _, err := env.Run(r.dir, chezmoi, addCmd...); err != nil {
		return fmt.Errorf("chezmoi add: %v", err)
	}
	p.Group("Add")
	p.OK("copied %s into the %s repo", tilde, r.name)
	// undo removes what chezmoi add just made in the repo; the original is
	// never touched
	undo := func(why error) error {
		if uerr := rollback(env, chezmoi, r, target, before); uerr != nil {
			return fmt.Errorf("%v; %s is untouched, but removing the repo copy failed: %v", why, tilde, uerr)
		}
		p.Group("Add")
		p.Info("removed the repo copy of %s; the original is untouched", tilde)
		return why
	}

	// which repo files hold it, and are they byte-identical?
	files, same, err := compare(env, chezmoi, r, target, fi)
	if err != nil {
		return undo(err)
	}

	// private: new denylist terms
	if where == "private" {
		terms, err := askTerms(in, w)
		if err != nil {
			return undo(err)
		}
		if len(terms) > 0 {
			list := filepath.Join(priv.dir, "denylist")
			if err := appendTerms(list, tilde, terms); err != nil {
				return undo(err)
			}
			p.Group("Add")
			p.OK("added %s to the denylist", plural(len(terms), "term", "terms"))
			files = append(files, "denylist")
		}
	}

	// dots check on what was added, before the original becomes a link
	ok, err := env.Check(env.Config, r.name, r.dir, files, w)
	if err != nil {
		return undo(fmt.Errorf("dots check: %w", err))
	}
	if !ok {
		if len(files) > 0 && files[len(files)-1] == "denylist" {
			p.Group("Add")
			p.Info("the new denylist terms stay in the private repo")
		}
		return undo(fmt.Errorf("dots check failed on the repo copy of %s (see above), so it wasn't added\n  fix the file, then: dots add %s", tilde, tilde))
	}

	if same {
		if _, err := env.Run(r.dir, chezmoi, applyCmd...); err != nil {
			return fmt.Errorf("chezmoi apply: %v", err)
		}
		p.Group("Add")
		if li, err := os.Lstat(target); err == nil && li.Mode()&os.ModeSymlink != 0 {
			p.OK("%s is now a symlink into the repo", tilde)
		} else {
			p.OK("%s now comes from the repo (as a copy: it's a template, private or executable)", tilde)
		}
	} else {
		p.Group("Add")
		p.Warn("the repo copy differs from %s, so the original is left as it is", tilde)
		p.Fix("compare them, then: dots apply --force %s", tilde)
	}

	return offerReview(env, in, r, files, tilde, rel)
}

// within says whether p is below dir.
func within(p, dir string) bool {
	return strings.HasPrefix(p, dir+string(filepath.Separator))
}

// snapshot records every path below dir (dir included), or nothing when
// dir doesn't exist, so rollback can tell what a run created.
func snapshot(dir string) (map[string]bool, error) {
	seen := map[string]bool{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if p == dir && errors.Is(err, os.ErrNotExist) {
				return filepath.SkipAll
			}
			return err
		}
		seen[p] = true
		return nil
	})
	return seen, err
}

// rollback removes the source entry chezmoi add made for target: its source
// path, everything below it, and its parent folders up to the source root,
// but only paths that weren't there before (before is a snapshot of the
// source root) and only folders left empty. Nothing outside the repo is
// touched.
func rollback(env Env, chezmoi string, r repo, target string, before map[string]bool) error {
	srcRoot := filepath.Join(r.dir, check.SourceRoot)
	out, err := env.Run(r.dir, chezmoi, append(append([]string{}, r.args...), "source-path", target)...)
	if err != nil {
		return fmt.Errorf("chezmoi source-path: %v", err)
	}
	src := strings.TrimSpace(string(out))
	if !filepath.IsAbs(src) {
		return fmt.Errorf("chezmoi source-path gave %q", src)
	}
	// compare with symlinks resolved in the folders above the entry, then
	// name it under srcRoot as the snapshot does
	resolved := filepath.Join(resolve(filepath.Dir(src)), filepath.Base(src))
	if !within(resolved, resolve(srcRoot)) {
		return fmt.Errorf("chezmoi put %s outside %s (%s)", target, srcRoot, src)
	}
	rel, _ := filepath.Rel(resolve(srcRoot), resolved)
	src = filepath.Join(srcRoot, rel)
	if before[src] {
		return nil // not created by this run: leave it
	}

	// the entry itself, deepest first
	var created []string
	err = filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			if p == src && errors.Is(err, os.ErrNotExist) {
				return filepath.SkipAll
			}
			return err
		}
		if !before[p] {
			created = append(created, p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	var failed []string
	for i := len(created) - 1; i >= 0; i-- {
		if err := os.Remove(created[i]); err != nil && !errors.Is(err, os.ErrNotExist) {
			failed = append(failed, created[i])
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("couldn't remove %s", strings.Join(failed, ", "))
	}

	// parent folders this run created, while empty
	for p := filepath.Dir(src); (p == srcRoot || within(p, srcRoot)) && !before[p]; p = filepath.Dir(p) {
		if os.Remove(p) != nil {
			break
		}
	}
	return nil
}

// managedTargets lists the absolute targets a repo manages: `chezmoi managed`
// when chezmoi is installed, else the repo's home/ tree translated by hand.
func managedTargets(env Env, chezmoi string, r repo) ([]string, error) {
	if chezmoi == "" {
		targets, err := check.Targets(r.dir)
		if err != nil {
			return nil, err
		}
		out := make([]string, len(targets))
		for i, t := range targets {
			out[i] = filepath.Join(env.Home, filepath.FromSlash(t))
		}
		return out, nil
	}
	args := append(append([]string{}, r.args...), "managed", "--path-style", "absolute", "--include", "files,symlinks,dirs")
	out, err := env.Run(r.dir, chezmoi, args...)
	if err != nil {
		return nil, err
	}
	var targets []string
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			targets = append(targets, filepath.Clean(l))
		}
	}
	return targets, nil
}

// ask asks public, private or unsure.
func ask(in *bufio.Reader, w io.Writer) (string, error) {
	fmt.Fprintln(w, rule)
	for i := 0; i < 3; i++ {
		fmt.Fprint(w, "Public, private or unsure? [public/private/unsure] ")
		line, err := in.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		switch answer {
		case "public":
			return "public", nil
		case "private", "priv":
			return "private", nil
		case "unsure", "u", "":
			if answer == "" && err != nil {
				fmt.Fprintln(w)
			}
			fmt.Fprintln(w, "unsure: going with private (promoting to public later is easy)")
			return "private", nil
		}
		if err != nil {
			return "", fmt.Errorf("no answer: %v", err)
		}
		fmt.Fprintln(w, `type "public", "private" or "unsure"`)
	}
	return "", errors.New("no clear answer")
}

// askTerms asks for new denylist terms.
func askTerms(in *bufio.Reader, w io.Writer) ([]string, error) {
	fmt.Fprint(w, "New private terms for the denylist (client, host, tool names; comma-separated, blank for none): ")
	line, err := in.ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(w)
		return nil, nil
	}
	var terms []string
	for _, t := range strings.Split(line, ",") {
		if t = strings.TrimSpace(t); t != "" {
			terms = append(terms, t)
		}
	}
	return terms, nil
}

// EscapeTerm turns a literal term into an extended regex matching it.
func EscapeTerm(t string) string {
	e := regexp.QuoteMeta(t)
	if strings.HasPrefix(e, "#") {
		e = "[#]" + e[1:] // a leading # would make the line a comment
	}
	return e
}

// appendTerms appends terms to the denylist under a comment naming the file.
// It only ever appends; terms already listed are skipped.
func appendTerms(list, tilde string, terms []string) error {
	existing, err := os.ReadFile(list)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	have := map[string]bool{}
	for _, l := range strings.Split(string(existing), "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var b strings.Builder
	if len(existing) > 0 && !bytes.HasSuffix(existing, []byte("\n")) {
		b.WriteByte('\n')
	}
	b.WriteString("\n# added with dots add " + tilde + "\n")
	n := 0
	for _, t := range terms {
		e := EscapeTerm(t)
		if have[e] {
			continue
		}
		have[e] = true
		b.WriteString(e + "\n")
		n++
	}
	if n == 0 {
		return nil
	}
	f, err := os.OpenFile(list, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// compare finds the repo files chezmoi made for target and checks each is
// byte-identical to the original. Paths returned are relative to the repo.
func compare(env Env, chezmoi string, r repo, target string, fi os.FileInfo) (files []string, same bool, err error) {
	var originals []string
	if fi.IsDir() {
		err := filepath.WalkDir(target, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				originals = append(originals, p)
			}
			return nil
		})
		if err != nil {
			return nil, false, err
		}
	} else {
		originals = []string{target}
	}
	if len(originals) == 0 {
		return nil, true, nil
	}
	args := append(append(append([]string{}, r.args...), "source-path"), originals...)
	out, err := env.Run(r.dir, chezmoi, args...)
	if err != nil {
		return nil, false, fmt.Errorf("chezmoi source-path: %v", err)
	}
	sources := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(sources) != len(originals) {
		return nil, false, fmt.Errorf("chezmoi source-path: got %d paths for %d files", len(sources), len(originals))
	}
	same = true
	for i, src := range sources {
		src = strings.TrimSpace(src)
		relSrc, err := filepath.Rel(r.dir, resolve(src))
		if err != nil || strings.HasPrefix(relSrc, "..") {
			return nil, false, fmt.Errorf("chezmoi put %s outside the repo (%s)", originals[i], src)
		}
		files = append(files, filepath.ToSlash(relSrc))
		oi, err := os.Lstat(originals[i])
		if err != nil {
			return nil, false, err
		}
		if !oi.Mode().IsRegular() {
			continue // a symlink becomes a symlink_ entry holding its destination
		}
		a, err := os.ReadFile(originals[i])
		if err != nil {
			return nil, false, err
		}
		b, err := os.ReadFile(src)
		if err != nil {
			return nil, false, err
		}
		if !bytes.Equal(a, b) {
			same = false
		}
	}
	return files, same, nil
}

// offerReview prints the commands that commit the new files for review and,
// in a GitStack repo with gs installed, runs them after a yes.
func offerReview(env Env, in *bufio.Reader, r repo, files []string, tilde, rel string) error {
	w := env.Out
	msg := fmt.Sprintf("%s: manage %s", area(rel), tilde)
	branch := "add-" + slug(rel)

	onDefault := false
	if cur, err := env.Run(r.dir, "git", "branch", "--show-current"); err == nil {
		def := defaultBranch(env, r.dir)
		onDefault = def == "" || strings.TrimSpace(string(cur)) == def
	}
	gsPath, gsErr := env.LookPath("gs")
	useGS := gsErr == nil && gitstackBacked(env, r.dir)

	tool := "git"
	if useGS {
		tool = "gs"
	}
	var cmds [][]string
	if onDefault {
		cmds = append(cmds, []string{tool, "switch", "-c", branch})
	}
	cmds = append(cmds, append([]string{tool, "add"}, files...))
	cmds = append(cmds, []string{tool, "commit", "-m", msg})
	if useGS {
		cmds = append(cmds, []string{"gs", "review", "create", "-t", msg})
	}

	p := ui.New(w)
	p.Group("Review")
	p.Info("to send it for review, in %s:", config.Collapse(r.dir))
	for _, c := range cmds {
		p.Detail("%s", shellJoin(c))
	}
	if !useGS {
		p.Detail("then push the branch and open a pull request")
		return nil
	}
	fmt.Fprint(w, "\n  ? Run these now? [y/N] ")
	line, _ := in.ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		p.Info("not run")
		return nil
	}
	for _, c := range cmds {
		fmt.Fprintf(w, "$ %s\n", shellJoin(c))
		name := c[0]
		if name == "gs" {
			name = gsPath // the gs that was checked, not whichever is first on PATH
		}
		out, err := env.Run(r.dir, name, c[1:]...)
		w.Write(out)
		if err != nil {
			return fmt.Errorf("%s: %v", shellJoin(c), err)
		}
	}
	return nil
}

// gitstackBacked is the GitStack detection check: a .gitstack folder, a
// .gitstack line in .gitignore, or refs under refs/gitstack/.
func gitstackBacked(env Env, dir string) bool {
	if fi, err := os.Stat(filepath.Join(dir, ".gitstack")); err == nil && fi.IsDir() {
		return true
	}
	if data, err := os.ReadFile(filepath.Join(dir, ".gitignore")); err == nil {
		re := regexp.MustCompile(`(?m)^/?\.gitstack(/\*?)?$`)
		if re.Match(data) {
			return true
		}
	}
	out, err := env.Run(dir, "git", "for-each-ref", "--count=1", "refs/gitstack/")
	return err == nil && strings.TrimSpace(string(out)) != ""
}

// defaultBranch is origin's HEAD, else main or master if one exists, else
// "" (a repo with no branches yet).
func defaultBranch(env Env, dir string) string {
	if out, err := env.Run(dir, "git", "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if b := strings.TrimSpace(string(out)); b != "" {
			return strings.TrimPrefix(b, "origin/")
		}
	}
	for _, b := range []string{"main", "master"} {
		if _, err := env.Run(dir, "git", "show-ref", "--verify", "--quiet", "refs/heads/"+b); err == nil {
			return b
		}
	}
	return ""
}

// area names the tool a target belongs to, for the commit message:
// .config/<tool>/..., else the first path component.
func area(rel string) string {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	name := parts[0]
	if (name == ".config" || name == ".local") && len(parts) > 1 {
		name = parts[1]
		if name == "share" || name == "bin" {
			if len(parts) > 2 {
				name = parts[2]
			}
		}
	}
	name = strings.TrimPrefix(name, ".")
	if ext := filepath.Ext(name); ext != "" && ext != name {
		name = strings.TrimSuffix(name, ext)
	}
	if name == "" {
		return "home"
	}
	return name
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// slug makes a branch-name-safe word from a target path.
func slug(rel string) string {
	s := nonSlug.ReplaceAllString(strings.ToLower(strings.TrimPrefix(filepath.Base(rel), ".")), "-")
	s = strings.Trim(s, "-")
	if s == "" {
		return "file"
	}
	return s
}

// shellJoin quotes args for display as a shell command.
func shellJoin(args []string) string {
	q := make([]string, len(args))
	safe := regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./~-]+$`)
	for i, a := range args {
		if safe.MatchString(a) {
			q[i] = a
		} else {
			q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(q, " ")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
