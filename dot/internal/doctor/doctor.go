// Package doctor implements `dots doctor`: it checks the machine and prints
// the results in groups through internal/ui. A group where every check is
// fine is one line; a problem is one line plus the command that fixes it; -v
// prints every check. It only reads, and exits nonzero only when a check
// fails. See ../../CONTRACT.md.
package doctor

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/behind"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fetch"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

const usage = `usage: dots doctor [-v]

  -v  print every check, not just the problems`

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fset := flag.NewFlagSet("dots doctor", flag.ContinueOnError)
	verbose := fset.Bool("v", false, "print every check, not just the problems")
	fset.Usage = func() { fmt.Fprintln(os.Stderr, usage) }
	if err := fset.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fset.NArg() > 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	p := ui.New(os.Stdout)
	p.Verbose = *verbose
	cfg, exists, err := config.Load()
	if err != nil {
		s := p.Section("Setup", "")
		s.Add(ui.Fail, fmt.Sprintf("the dots config can't be read: %v", err), "$EDITOR "+shellPath(config.Path()))
		s.Done()
		p.Summary("")
		return 1
	}
	Run(cfg, exists, p)
	p.Summary("everything ok")
	if _, fails := p.Problems(); fails > 0 {
		return 1
	}
	return 0
}

// Run runs every check and prints them, a group at a time. exists says
// whether the config file cfg came from exists.
func Run(cfg config.Config, exists bool, p *ui.Printer) {
	full := cfg.Profile == "full"

	good := "config, tools, both repos clean and up to date"
	if !full {
		good = "config, git, the repo clean and up to date"
	}
	setup := p.Section("Setup", good)
	checkConfig(setup, cfg, exists)
	checkTools(setup, full)
	checkRepos(setup, cfg)
	checkBehind(setup, cfg)
	setup.Done()

	good = "applied, nothing skipped, no broken or leftover links"
	if !full {
		good = "corp links in place, no broken links"
	}
	files := p.Section("Files", good)
	checkDotsCopies(files)
	checkLinks(files, cfg)
	if full {
		checkPlan(files, cfg)
		checkLeftovers(files, cfg)
	} else {
		checkCorpLinks(files, cfg)
	}
	files.Done()
	if !full {
		return
	}

	tools := p.Section("Tools", "mise has no problems")
	checkMise(tools)
	tools.Done()

	o := readOrgs()
	good = "signing on; ~/.gitconfig overrides nothing"
	if names := o.names(); len(names) > 0 {
		good = "signing on; personal and " + joinAnd(names) + " identities right"
	}
	git := p.Section("Git", good)
	checkSigning(git)
	checkGitconfigOverrides(git)
	checkIdentities(git, o)
	git.Done()

	op := opState()
	good = "ssh agent answers"
	if op != opMissing {
		good += "; " + op.String()
	}
	secrets := p.Section("Secrets", good)
	checkSSHAgent(secrets)
	checkOp(secrets, op)
	secrets.Done()
}

var short = run.Runner{Timeout: 10 * time.Second}

func checkConfig(s *ui.Section, cfg config.Config, exists bool) {
	if !exists {
		s.Add(ui.Warn, "there's no dots config yet, so dots uses the defaults", "dots init")
		return
	}
	s.OK("config %s, profile %s", config.Collapse(config.Path()), cfg.Profile)
}

func checkTools(s *ui.Section, full bool) {
	type tool struct {
		name     string
		what     string // how a problem line names it
		required bool
		fix      string
	}
	gitFix := ""
	if runtime.GOOS == "darwin" {
		gitFix = "xcode-select --install"
	}
	tools := []tool{{"git", "git", true, gitFix}}
	if full {
		opFix := ""
		if runtime.GOOS == "darwin" {
			opFix = "brew install --cask 1password-cli"
		}
		tools = append(tools,
			tool{"chezmoi", "chezmoi", true, "dots init"},
			tool{"mise", "mise", true, "dots init"},
			tool{"gh", "gh", false, "mise install"},
			tool{"gs", "GitStack (gs)", false, "mise install"},
			tool{"op", "the 1Password CLI (op)", false, opFix},
			tool{"claude", "Claude Code", false, "curl -fsSL https://claude.ai/install.sh | bash"},
		)
	}
	for _, t := range tools {
		mark := ui.Warn
		if t.required {
			mark = ui.Fail
		}
		var fixes []string
		if t.fix != "" {
			fixes = []string{t.fix}
		}
		p, ok := run.Look(t.name)
		if t.name == "gs" {
			p, ok = run.GitStack()
			if other, err := exec.LookPath("gs"); !ok && err == nil {
				s.Add(mark, fmt.Sprintf("the gs on PATH (%s) is Ghostscript, not GitStack", config.Collapse(other)), fixes...)
				continue
			}
		}
		if ok {
			s.OK("%s at %s", t.name, config.Collapse(p))
			continue
		}
		s.Add(mark, t.what+" isn't installed", fixes...)
	}
}

// checkDotsCopies warns when more than one dots is on PATH: the first one
// runs, and an old copy (an earlier go install that went to another folder)
// quietly hides fixes.
func checkDotsCopies(s *ui.Section) {
	copies := dotsCopies(os.Getenv("PATH"))
	switch len(copies) {
	case 0:
		return
	case 1:
		s.OK("one dots on PATH: %s", config.Collapse(copies[0]))
		return
	}
	var shown, stale []string
	gobin := filepath.Join(config.Home(), "go", "bin", "dots")
	keep := copies[0]
	if slices.Contains(copies, gobin) {
		keep = gobin // where go install puts it
	}
	for _, c := range copies {
		shown = append(shown, config.Collapse(c))
		if c != keep {
			stale = append(stale, shellPath(c))
		}
	}
	s.Add(ui.Warn, fmt.Sprintf("dots is on PATH %d times, and the first one runs: %s", len(copies), strings.Join(shown, ", ")),
		"rm "+strings.Join(stale, " "))
}

// dotsCopies lists every executable named dots in the folders of path, in
// PATH order, each file once (a folder listed twice, or two links to one file,
// count once).
func dotsCopies(path string) []string {
	var out []string
	seen := map[string]bool{}
	for _, dir := range filepath.SplitList(path) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, "dots")
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() || fi.Mode().Perm()&0o111 == 0 {
			continue
		}
		real, err := filepath.EvalSymlinks(p)
		if err != nil {
			real = p
		}
		if seen[real] {
			continue
		}
		seen[real] = true
		out = append(out, p)
	}
	return out
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func checkRepos(s *ui.Section, cfg config.Config) {
	for _, repo := range cfg.Repos() {
		where := config.Collapse(repo.Dir)
		if !run.IsRepo(repo.Dir) {
			mark := ui.Fail
			if repo.Private {
				mark = ui.Warn
			}
			s.Add(mark, fmt.Sprintf("%s isn't cloned at %s", repo.Name, where), "dots init")
			continue
		}
		branch, def := run.CurrentBranch(repo.Dir), run.DefaultBranch(repo.Dir)
		var switchFix []string
		if def != "" {
			switchFix = []string{"git -C " + shellPath(repo.Dir) + " switch " + def}
		}
		switch {
		case branch == "":
			s.Add(ui.Warn, repo.Name+" isn't on a branch, so dots update won't bring it up to date", switchFix...)
		case def != "" && branch != def:
			s.Add(ui.Warn, fmt.Sprintf("%s is on branch %s, not %s, so dots update won't bring it up to date", repo.Name, branch, def), switchFix...)
		default:
			s.OK("%s at %s, on %s", repo.Name, where, branch)
		}
		dirty, err := run.Dirty(repo.Dir)
		switch {
		case err != nil:
			s.Add(ui.Warn, "can't tell whether "+repo.Name+" has uncommitted changes", "git -C "+shellPath(repo.Dir)+" status")
		case dirty != "":
			n := len(strings.Split(dirty, "\n"))
			s.Add(ui.Warn, fmt.Sprintf("%s has %s", repo.Name, plural(n, "uncommitted change", "uncommitted changes")), "dots status")
		default:
			s.OK("%s clean", repo.Name)
		}
	}
}

func checkBehind(s *ui.Section, cfg config.Config) {
	for _, b := range behind.Counts(cfg) {
		switch {
		case !b.OK:
			// not cloned (reported above) or no upstream
		case b.Behind > 0:
			s.Add(ui.Warn, fmt.Sprintf("%s is %s behind", b.Name, plural(b.Behind, "commit", "commits")), "dots update")
		default:
			s.OK("%s up to date with the last fetch", b.Name)
		}
	}
	age, ok := fetch.StampAge()
	switch {
	case !ok:
		s.Add(ui.Warn, "dots has never fetched the repos", "dots fetch")
	case age > 7*24*time.Hour:
		s.Add(ui.Warn, "the repos were last fetched "+ago(age), "dots fetch")
	default:
		s.OK("last fetched %s", ago(age))
	}
}

// ago says how long ago something was, in the largest whole unit.
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return plural(int(d.Minutes()), "minute", "minutes") + " ago"
	case d < 48*time.Hour:
		return plural(int(d.Hours()), "hour", "hours") + " ago"
	}
	return plural(int(d.Hours()/24), "day", "days") + " ago"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// joinAnd joins items as "a", "a and b", "a, b and c".
func joinAnd(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// shellPath writes p for a fix line: as ~/... when it can, quoted when the
// shell would split or expand it.
func shellPath(p string) string {
	c := config.Collapse(p)
	if !strings.ContainsAny(c, " \t'\"$`\\*?[](){}&;|<>!#") {
		return c
	}
	q := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	if rest, ok := strings.CutPrefix(c, "~/"); ok {
		return "~/" + q(rest)
	}
	return q(c)
}

func shellPaths(ps []string) string {
	var out []string
	for _, p := range ps {
		out = append(out, shellPath(p))
	}
	return strings.Join(out, " ")
}

func collapseAll(ps []string) []string {
	var out []string
	for _, p := range ps {
		out = append(out, config.Collapse(p))
	}
	return out
}

// checkLinks looks for broken symlinks into the repos at the top of $HOME and
// in ~/.config, ~/.claude and ~/.agents (a few levels deep).
func checkLinks(s *ui.Section, cfg config.Config) {
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	home := config.Home()
	var broken []string
	consider := func(p string) {
		dest, err := fsx.LinkDest(p)
		if err != nil || !repos.Contains(dest) {
			return
		}
		if _, err := os.Stat(p); err != nil {
			broken = append(broken, p)
		}
	}
	if entries, err := os.ReadDir(home); err == nil {
		for _, e := range entries {
			if e.Type()&fs.ModeSymlink != 0 {
				consider(filepath.Join(home, e.Name()))
			}
		}
	}
	for _, d := range []string{".config", ".claude", ".agents"} {
		root := filepath.Join(home, d)
		_ = filepath.WalkDir(root, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.IsDir() && strings.Count(strings.TrimPrefix(p, root), string(filepath.Separator)) >= 3 {
				return filepath.SkipDir
			}
			if e.Type()&fs.ModeSymlink != 0 {
				consider(p)
			}
			return nil
		})
	}
	if len(broken) == 0 {
		s.OK("no broken links into the repos")
		return
	}
	s.Add(ui.Warn, fmt.Sprintf("%s to files the repos no longer have: %s",
		plural(len(broken), "link points", "links point"), ui.List(collapseAll(broken), 5)),
		"rm "+shellPaths(broken))
}

// checkPlan works out what dots apply would do (changing nothing) and
// reports skips and changes not made yet.
func checkPlan(s *ui.Section, cfg config.Config) {
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	for _, repo := range cfg.Repos() {
		c := apply.NewChezmoi(cfg, repo, false)
		if err := c.Ready(); err != nil {
			if run.IsRepo(repo.Dir) {
				s.Add(ui.Warn, repo.Name+" isn't set up for dots apply", "dots init")
			}
			continue
		}
		plan, err := apply.MakePlan(c, repos, nil)
		if err != nil {
			s.Add(ui.Fail, fmt.Sprintf("can't work out what dots apply would change from %s: %s", repo.Name, firstLine(err.Error())),
				"dots apply --dry-run")
			continue
		}
		changes, _ := plan.Counts()
		switch {
		case len(plan.Skips) > 0:
			s.Add(ui.Warn, fmt.Sprintf("dots apply skips %s from %s because something else is there: %s",
				plural(len(plan.Skips), "file", "files"), repo.Name, ui.List(collapseAll(plan.Skips), 5)),
				skipFixes(plan.Skips)...)
		case changes > 0:
			s.Add(ui.Warn, fmt.Sprintf("%s has %s dots apply hasn't made yet", repo.Name, plural(changes, "change", "changes")),
				"dots apply")
		default:
			s.OK("%s applied, nothing skipped", repo.Name)
		}
	}
}

// skipFixes says what to do about skipped targets: dots adopt keeps a git or
// ssh config's settings; anything else is replaced with --force.
func skipFixes(skips []string) []string {
	var adopt, force []string
	for _, s := range skips {
		if _, ok := apply.AdoptableFor(s); ok {
			adopt = append(adopt, s)
		} else {
			force = append(force, s)
		}
	}
	var fixes []string
	if len(adopt) > 0 {
		fixes = append(fixes, "dots adopt "+shellPaths(adopt))
	}
	if len(force) > 0 {
		fixes = append(fixes, "dots apply --force "+shellPaths(force)+" (replaces what's there; move it aside first to keep it)")
	}
	return fixes
}

// checkLeftovers warns about links into either clone that neither source
// manages: leftovers from the old install scripts, which point at legacy
// repo files that go away when those scripts are retired.
func checkLeftovers(s *ui.Section, cfg config.Config) {
	managed := map[string]bool{}
	for _, repo := range cfg.Repos() {
		c := apply.NewChezmoi(cfg, repo, false)
		if c.Ready() != nil {
			if !repo.Private {
				return // can't tell what the public source manages
			}
			continue
		}
		m, err := c.Managed()
		if err != nil {
			s.Add(ui.Warn, "can't list what "+repo.Name+" manages, so leftover links weren't checked", "dots apply --dry-run")
			return
		}
		for t := range m {
			managed[t] = true
		}
	}
	links := leftoverLinks(config.Home(), fsx.NewRepos(cfg.RepoDirs()...), managed)
	if len(links) == 0 {
		s.OK("no leftover links: every link into the repos is managed")
		return
	}
	var paths []string
	for _, l := range links {
		paths = append(paths, l[0])
	}
	s.Add(ui.Warn, fmt.Sprintf("%s into the repos that neither repo manages (left by the old install scripts?): %s",
		plural(len(links), "old link points", "old links point"), ui.List(collapseAll(paths), 5)),
		"rm "+shellPaths(paths))
}

// leftoverLinks lists links into the repos that aren't managed targets, as
// (link, destination) pairs. To stay cheap it looks only at the entries of
// ~, ~/.config, ~/.claude and ~/.ssh and one level below each, and never
// inside the clones.
func leftoverLinks(home string, repos fsx.Repos, managed map[string]bool) [][2]string {
	var links [][2]string
	seen := map[string]bool{}
	var visit func(dir string, depth int)
	visit = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			switch {
			case e.Type()&fs.ModeSymlink != 0:
				if seen[p] {
					continue
				}
				seen[p] = true
				if repos.IsClone(p) {
					continue // the configured clone path, linking to the real clone
				}
				dest, err := fsx.LinkDest(p)
				if err == nil && repos.Contains(dest) && !managed[p] {
					links = append(links, [2]string{p, dest})
				}
			case e.IsDir() && depth > 0 && !repos.Contains(p):
				visit(p, depth-1)
			}
		}
	}
	for _, d := range []string{"", ".config", ".claude", ".ssh"} {
		visit(filepath.Join(home, d), 1)
	}
	sort.Slice(links, func(i, j int) bool { return links[i][0] < links[j][0] })
	return links
}

var miseProblem = regexp.MustCompile(`^\d+\.\s+(.*)$`)

func checkMise(s *ui.Section) {
	if !run.Has("mise") {
		return
	}
	out, err := short.Output("mise", "doctor")
	if err == nil {
		s.OK("mise has no problems")
		return
	}
	problems := miseProblems(out)
	if len(problems) == 0 {
		s.Add(ui.Warn, "mise reports a problem", "mise doctor")
		return
	}
	var missing []string
	for _, p := range problems {
		if m := miseMissing.FindStringSubmatch(p); m != nil {
			missing = append(missing, toolName(m[1]))
			continue
		}
		text, fix := misePlain(p)
		s.Add(ui.Warn, text, fix)
	}
	switch len(missing) {
	case 0:
	case 1:
		s.Add(ui.Warn, missing[0]+" isn't installed", "dots apply")
	default:
		s.Add(ui.Warn, fmt.Sprintf("%d tools aren't installed: %s", len(missing), ui.List(missing, 6)), "dots apply")
	}
}

// miseMissing matches mise doctor's "tool npm:cf@0.15.0 is not installed".
var miseMissing = regexp.MustCompile(`tool (\S+) is not installed`)

// toolName is a mise tool spec for people: npm:cf@0.15.0 is "cf",
// aqua:jqlang/jq@latest "jq".
func toolName(spec string) string {
	if i := strings.LastIndexByte(spec, '@'); i > 0 {
		spec = spec[:i]
	}
	if i := strings.IndexByte(spec, ':'); i >= 0 {
		spec = spec[i+1:]
	}
	if i := strings.LastIndexByte(spec, '/'); i >= 0 {
		spec = spec[i+1:]
	}
	return spec
}

// misePlain turns one of mise doctor's problems into a short line and its
// fix.
func misePlain(problem string) (text, fix string) {
	if strings.Contains(problem, "not activated") {
		return "mise isn't active in this shell", "open a new terminal (the shell config activates it)"
	}
	first, _, _ := strings.Cut(problem, ". ")
	return "mise: " + strings.TrimSuffix(first, "."), "mise doctor"
}

// miseProblems pulls the numbered items out of mise doctor's "N problems
// found:" section, joining each item's wrapped lines.
func miseProblems(out string) []string {
	var problems []string
	inProblems := false
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasSuffix(t, "found:"):
			inProblems = strings.Contains(t, "problem")
		case !inProblems || t == "":
		case miseProblem.MatchString(t):
			problems = append(problems, miseProblem.FindStringSubmatch(t)[1])
		case len(problems) > 0:
			problems[len(problems)-1] += " " + t
		}
	}
	return problems
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

func checkSSHAgent(s *ui.Section) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		s.Add(ui.Warn, "there's no ssh agent in this shell", "open a new terminal")
		return
	}
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		s.Add(ui.Fail, "the ssh agent doesn't answer", "open a new terminal")
		return
	}
	conn.Close()
	if !run.Has("ssh-add") {
		s.OK("ssh agent answers")
		return
	}
	_, err = short.Output("ssh-add", "-l")
	switch run.ExitCode(err) {
	case -1, 0:
		if err == nil {
			s.OK("ssh agent answers, keys loaded")
		} else {
			s.Add(ui.Warn, "can't list the ssh agent's keys", "ssh-add -l")
		}
	case 1:
		// Normal with key files in ~/.ssh: ssh reads them itself.
		s.OK("ssh agent answers, no keys in it (ssh uses the key files in ~/.ssh; dots sec ssh-add loads 1Password ones)")
	default:
		s.Add(ui.Fail, "the ssh agent answers but won't list its keys", "ssh-add -l")
	}
}

// checkSigning asks git for the values it uses: plain git config --get from
// $HOME, which reads every config file and follows includes. --global would
// read only ~/.gitconfig whenever that exists, even empty, and miss
// ~/.config/git/config.
func checkSigning(s *ui.Section) {
	get := func(k string) string {
		v, _ := run.Git(config.Home(), "config", "--get", k)
		return v
	}
	format, key, sign := get("gpg.format"), get("user.signingkey"), get("commit.gpgsign")
	switch {
	case key == "":
		s.Add(ui.Warn, "commits aren't signed: git has no signing key", "dots apply")
	case sign != "true":
		s.Add(ui.Warn, "a signing key is set, but commits aren't signed", "dots apply")
	case format != "ssh":
		s.Add(ui.Warn, fmt.Sprintf("commits are signed with %s, not ssh", orDefault(format, "gpg")), "dots apply")
	default:
		s.OK("commits signed with ssh")
	}
}

// checkGitconfigOverrides: git reads ~/.gitconfig after ~/.config/git/config,
// so a key set in both takes ~/.gitconfig's value, and an include there loads
// last of all. ~/.gitconfig is left to tools (gs, gh, gcloud) by design, but
// identity, signing or pull settings carried over from before dots would win
// silently over the managed ones.
func checkGitconfigOverrides(s *ui.Section) {
	home := config.Home()
	user := filepath.Join(home, ".gitconfig")
	if _, err := os.Stat(user); err != nil {
		return
	}
	userKeys := gitKeys(home, "--file", user)
	managed := map[string]bool{}
	for _, k := range gitKeys(home, "--file", filepath.Join(home, ".config", "git", "config"), "--includes") {
		managed[k] = true
	}
	var over []string
	seen := map[string]bool{}
	for _, k := range userKeys {
		if seen[k] {
			continue
		}
		seen[k] = true
		if managed[k] || strings.HasPrefix(k, "include.") || strings.HasPrefix(k, "includeif.") {
			over = append(over, k)
		}
	}
	if len(over) == 0 {
		s.OK("~/.gitconfig overrides nothing dots sets")
		return
	}
	s.Add(ui.Warn, fmt.Sprintf("~/.gitconfig sets %s, and git reads it last, so it wins over dots", strings.Join(over, ", ")),
		"move what you want to keep to ~/.config/git/local.gitconfig, then delete it from ~/.gitconfig")
}

// orgs is what ~/.config/git/orgs.gitconfig (the private repo writes it)
// says: one identity per includeIf.
type orgs struct {
	path string // "" when there is no such file
	ids  []orgIdentity
	err  error
}

type orgIdentity struct {
	name string // the identity file's name without .gitconfig
	cond string // the includeIf condition
	file string
}

func readOrgs() orgs {
	path := filepath.Join(config.Home(), ".config", "git", "orgs.gitconfig")
	if _, err := os.Stat(path); err != nil {
		return orgs{}
	}
	o := orgs{path: path}
	out, err := short.In(config.Home()).Output("git", "config", "--file", path, "-z", "--get-regexp", `^includeif\.`)
	if err != nil && run.ExitCode(err) != 1 { // 1: no includeIf at all
		o.err = err
		return o
	}
	for _, entry := range strings.Split(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		if !strings.HasSuffix(key, ".path") || len(key) <= len("includeif..path") {
			continue
		}
		file := config.Expand(value)
		if !filepath.IsAbs(file) {
			file = filepath.Join(filepath.Dir(path), file)
		}
		o.ids = append(o.ids, orgIdentity{
			name: strings.TrimSuffix(filepath.Base(file), ".gitconfig"),
			cond: key[len("includeif.") : len(key)-len(".path")],
			file: file,
		})
	}
	return o
}

// names lists the identities, each once, in file order.
func (o orgs) names() []string {
	var names []string
	for _, id := range o.ids {
		if !slices.Contains(names, id.name) {
			names = append(names, id.name)
		}
	}
	return names
}

// checkIdentities checks each per-org identity the way git applies it: in a
// throwaway repo where the includeIf condition holds, plain git config --get
// must give the identity file's email, signing key and ssh command. Anything
// git loads later (a [user] in ~/.gitconfig, an older include) wins over the
// identity, and the org's repos then commit as someone else without a word.
func checkIdentities(s *ui.Section, o orgs) {
	switch {
	case o.path == "":
		return
	case o.err != nil:
		s.Add(ui.Warn, "can't read the per-org identities in "+config.Collapse(o.path),
			"git config --file "+shellPath(o.path)+" --list")
		return
	case len(o.ids) == 0:
		s.OK("no per-org identities in %s", config.Collapse(o.path))
		return
	}
	// the GitHub signing keys, fetched once, on first need
	var ghKeys []string
	ghFetched, ghOK := false, false
	registered := func(pub string) (yes, known bool) {
		if !ghFetched {
			ghKeys, ghOK = githubSigningKeys()
			ghFetched = true
		}
		return slices.ContainsFunc(ghKeys, func(k string) bool { return keyID(k) == keyID(pub) }), ghOK
	}
	// one identity file may serve several conditions
	var files []string
	conds := map[string][]string{}
	name := map[string]string{}
	for _, id := range o.ids {
		if _, ok := conds[id.file]; !ok {
			files = append(files, id.file)
		}
		conds[id.file] = append(conds[id.file], id.cond)
		name[id.file] = id.name
	}
	for _, f := range files {
		checkIdentity(s, name[f], f, conds[f], registered)
	}
}

// identityKeys are the settings an identity sets and a repo must end up with.
var identityKeys = []string{"user.email", "user.signingkey", "core.sshCommand"}

// checkIdentity checks one identity file under each of its conditions. A
// condition that checks out is one ok line (shown with -v); a problem is one
// line however many conditions share it.
func checkIdentity(s *ui.Section, id, file string, conds []string, registered func(pub string) (bool, bool)) {
	if _, err := os.Stat(file); err != nil {
		s.Add(ui.Warn, fmt.Sprintf("the %s identity's file %s is missing", id, config.Collapse(file)), "dots apply")
		return
	}
	want := gitValues(config.Home(), "--file", file, "--includes")
	email, key, ssh := want["user.email"], want["user.signingkey"], want["core.sshCommand"]

	type problem struct {
		text, fix string
		where     []string // the conditions it shows under; none for the file itself
	}
	var problems []*problem
	note := func(cond, text, fix string) {
		i := slices.IndexFunc(problems, func(p *problem) bool { return p.text == text })
		if i < 0 {
			problems = append(problems, &problem{text: text, fix: fix})
			i = len(problems) - 1
		}
		if cond != "" {
			problems[i].where = append(problems[i].where, cond)
		}
	}
	showOrigin := func(k string) string {
		return "git config --show-origin --get-all " + k + " (inside one of its repos) shows what sets it"
	}

	if email == "" {
		note("", config.Collapse(file)+" sets no email", "")
	}
	if strings.HasPrefix(key, "~/") || filepath.IsAbs(key) {
		path := config.Expand(key)
		if _, err := os.Stat(path); err != nil {
			note("", "its signing key "+config.Collapse(path)+" doesn't exist", "")
		} else if pubPath, pub := publicKey(path); pub != "" {
			if yes, known := registered(pub); known && !yes {
				note("", "its signing key isn't on GitHub, so its commits show as unverified",
					"gh ssh-key add "+shellPath(pubPath)+" --type signing")
			}
		}
	}
	checked := 0
	for _, cond := range conds {
		dir, done, skip, err := conditionRepo(cond)
		if skip != "" {
			s.Add(ui.Info, fmt.Sprintf("%s %s: skipped, %s", id, showCond(cond), skip))
			continue
		}
		checked++
		if err != nil {
			note(cond, "can't make a repo to check it in", "")
			continue
		}
		got := gitValues(dir)
		done()
		if email != "" && got["user.email"] != email {
			note(cond, fmt.Sprintf("commits use %s, not %s", orDefault(got["user.email"], "no email"), email), showOrigin("user.email"))
		}
		if got["user.signingkey"] != key {
			note(cond, fmt.Sprintf("commits are signed with %s, not %s", showKey(got["user.signingkey"]), showKey(key)), showOrigin("user.signingkey"))
		}
		if got["core.sshCommand"] != ssh {
			note(cond, fmt.Sprintf("git runs ssh as %q, not %q", got["core.sshCommand"], ssh), showOrigin("core.sshCommand"))
		}
		if !slices.ContainsFunc(problems, func(p *problem) bool { return slices.Contains(p.where, cond) }) {
			s.OK("%s: %s %s", id, orDefault(email, "no email"), showCond(cond))
		}
	}
	for _, p := range problems {
		text := "the " + id + " identity: " + p.text
		if len(p.where) > 0 && len(p.where) < checked {
			var where []string
			for _, c := range p.where {
				where = append(where, showCond(c))
			}
			text += " (" + ui.List(where, 3) + ")"
		}
		var fixes []string
		if p.fix != "" {
			fixes = []string{p.fix}
		}
		s.Add(ui.Warn, text, fixes...)
	}
}

// showCond says where an includeIf condition applies, for a report line.
func showCond(cond string) string {
	switch {
	case strings.HasPrefix(cond, "gitdir:"):
		return "in " + strings.TrimPrefix(cond, "gitdir:")
	case strings.HasPrefix(cond, "hasconfig:remote.*.url:"):
		return "for remotes " + strings.TrimPrefix(cond, "hasconfig:remote.*.url:")
	}
	return "when " + cond
}

// conditionRepo makes a throwaway repo where the includeIf condition holds
// and returns it with a func that removes it. For a condition it can't
// reproduce, or a folder this machine doesn't have, it returns skip, the
// reason, and makes nothing.
func conditionRepo(cond string) (dir string, done func(), skip string, err error) {
	var parent, url string
	switch {
	case strings.HasPrefix(cond, "gitdir:"):
		pat := strings.TrimPrefix(cond, "gitdir:")
		if !strings.HasSuffix(pat, "/") || strings.ContainsAny(pat, "*?[") ||
			!(strings.HasPrefix(pat, "~/") || filepath.IsAbs(pat)) {
			return "", nil, "can only check a gitdir:<folder>/ condition", nil
		}
		// git matches gitdir against the repo's real path, so a repo made
		// through a symlinked folder must be made at the real one.
		parent, err = filepath.EvalSymlinks(config.Expand(pat))
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil, "the folder isn't on this machine", nil
		}
		if err != nil {
			return "", nil, "", err
		}
	case strings.HasPrefix(cond, "hasconfig:remote.*.url:"):
		pat := strings.TrimPrefix(cond, "hasconfig:remote.*.url:")
		url = strings.ReplaceAll(strings.ReplaceAll(pat, "**", "dots-doctor/check"), "*", "x")
		parent = os.TempDir()
	default:
		return "", nil, "can't check this kind of condition", nil
	}
	dir, err = os.MkdirTemp(parent, ".dots-doctor-")
	if err != nil {
		return "", nil, "", err
	}
	done = func() { os.RemoveAll(dir) }
	git := short.In(dir)
	if _, err = git.Output("git", "init", "-q"); err == nil && url != "" {
		_, err = git.Output("git", "remote", "add", "origin", url)
	}
	if err != nil {
		done()
		return "", nil, "", err
	}
	return dir, done, "", nil
}

// gitValues reads identityKeys with git config --get in dir, adding args
// (empty for each one git doesn't set).
func gitValues(dir string, args ...string) map[string]string {
	vals := map[string]string{}
	for _, k := range identityKeys {
		vals[k], _ = short.In(dir).Output("git", append(append([]string{"config"}, args...), "--get", k)...)
	}
	return vals
}

// showKey shortens a signing key for a report line: a path as ~/..., a
// literal key as its type and first characters.
func showKey(key string) string {
	switch {
	case key == "":
		return "no key"
	case strings.HasPrefix(key, "~/") || filepath.IsAbs(key):
		return config.Collapse(config.Expand(key))
	}
	f := strings.Fields(strings.TrimPrefix(key, "key::"))
	if len(f) >= 2 && len(f[1]) > 16 {
		return f[0] + " " + f[1][:16] + "..."
	}
	return key
}

// publicKey returns the public key file for a signing key path (the path
// itself when it is a .pub, else <path>.pub) and its contents, or "" when
// there is none.
func publicKey(path string) (pubPath, key string) {
	pubPath = path
	if !strings.HasSuffix(path, ".pub") {
		pubPath += ".pub"
	}
	b, err := os.ReadFile(pubPath)
	if err != nil {
		return "", ""
	}
	return pubPath, strings.TrimSpace(string(b))
}

// keyID is a public key's type and base64 blob, without its comment.
func keyID(pub string) string {
	f := strings.Fields(pub)
	if len(f) < 2 {
		return pub
	}
	return f[0] + " " + f[1]
}

// githubSigningKeys lists the SSH signing keys on the gh account; ok is false
// when gh is missing or fails, and then nothing is said about registration.
// A var so tests never reach the network.
var githubSigningKeys = func() (keys []string, ok bool) {
	if !run.Has("gh") {
		return nil, false
	}
	out, err := run.Runner{Timeout: 5 * time.Second}.Output("gh", "api", "--paginate", "user/ssh_signing_keys", "--jq", ".[].key")
	if err != nil {
		return nil, false
	}
	for _, k := range strings.Split(out, "\n") {
		if k != "" {
			keys = append(keys, k)
		}
	}
	return keys, true
}

// gitKeys lists the keys git config --list --name-only prints for args
// (lower-cased section and key, as git prints them).
func gitKeys(dir string, args ...string) []string {
	out, err := run.Git(dir, append(append([]string{"config"}, args...), "--list", "--name-only")...)
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// opStatus is where the 1Password CLI stands. Not being signed in is fine:
// nothing needs 1Password until dots sec reads a secret, and it signs in then.
type opStatus int

const (
	opMissing opStatus = iota
	opSignedOut
	opSignedIn
)

func (o opStatus) String() string {
	switch o {
	case opSignedIn:
		return "1Password signed in"
	case opSignedOut:
		if runtime.GOOS == "darwin" {
			return "1Password ready (Touch ID on first use)"
		}
		return "1Password ready (signs in on first use)"
	}
	return "no 1Password CLI"
}

func opState() opStatus {
	if !run.Has("op") {
		return opMissing
	}
	if _, err := short.Output("op", "whoami"); err != nil {
		return opSignedOut
	}
	return opSignedIn
}

// checkOp reports 1Password; a missing op is reported with the tools.
func checkOp(s *ui.Section, o opStatus) {
	if o != opMissing {
		s.OK("%s", o)
	}
}

func checkCorpLinks(s *ui.Section, cfg config.Config) {
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	var missing []string
	for _, l := range apply.CorpLinks(cfg.PublicDir) {
		if res, err := repos.Link(l.Source, l.Target, true); err != nil || res != fsx.Unchanged {
			missing = append(missing, config.Collapse(l.Target))
		}
	}
	if len(missing) == 0 {
		s.OK("corp links in place")
		return
	}
	s.Add(ui.Warn, fmt.Sprintf("%s in place: %s", plural(len(missing), "corp link isn't", "corp links aren't"), ui.List(missing, 5)),
		"dots apply")
}
