// Package doctor implements `dots doctor`: one line per check, ok, warn or
// fail. It only reads; it exits nonzero only when a check fails. See
// ../../CONTRACT.md.
package doctor

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
)

// Level is a check's outcome.
type Level int

const (
	OK Level = iota
	Warn
	Fail
)

func (l Level) String() string { return [...]string{"ok", "warn", "fail"}[l] }

// Report collects check lines.
type Report struct {
	out   io.Writer
	fails int
	warns int
}

func (r *Report) add(l Level, format string, a ...any) {
	switch l {
	case Fail:
		r.fails++
	case Warn:
		r.warns++
	}
	fmt.Fprintf(r.out, "%-5s %s\n", l, fmt.Sprintf(format, a...))
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fset := flag.NewFlagSet("dots doctor", flag.ContinueOnError)
	if err := fset.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fset.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: dots doctor")
		return 2
	}
	cfg, exists, err := config.Load()
	r := &Report{out: os.Stdout}
	if err != nil {
		r.add(Fail, "config: %v", err)
		return 1
	}
	if !exists {
		r.add(Warn, "config: %s doesn't exist; using defaults (dots init writes it)", config.Collapse(config.Path()))
	} else {
		r.add(OK, "config: %s (profile %s)", config.Collapse(config.Path()), cfg.Profile)
	}
	Run(cfg, r)
	fmt.Printf("\n%d failed, %d warning(s)\n", r.fails, r.warns)
	if r.fails > 0 {
		return 1
	}
	return 0
}

// Run runs every check.
func Run(cfg config.Config, r *Report) {
	full := cfg.Profile == "full"
	checkDotsCopies(r)
	checkTools(full, r)
	checkRepos(cfg, r)
	checkBehind(cfg, r)
	checkLinks(cfg, r)
	if full {
		checkPlan(cfg, r)
		checkLeftovers(cfg, r)
		checkMise(r)
		checkSSHAgent(r)
		checkSigning(r)
		checkGitconfigOverrides(r)
		checkIdentities(r)
		checkOp(r)
	} else {
		checkCorpLinks(cfg, r)
	}
}

var short = run.Runner{Timeout: 10 * time.Second}

func checkTools(full bool, r *Report) {
	type tool struct {
		name     string
		required bool
		why      string
	}
	tools := []tool{{"git", true, ""}}
	if full {
		tools = append(tools,
			tool{"chezmoi", true, "dots init installs it"},
			tool{"mise", true, "dots init installs it"},
			tool{"gh", false, "mise installs it"},
			tool{"gs", false, "mise installs it"},
			tool{"op", false, "1Password CLI, for dots sec"},
			tool{"claude", false, "Claude Code"},
		)
	}
	for _, t := range tools {
		p, ok := run.Look(t.name)
		if t.name == "gs" {
			p, ok = run.GitStack()
			if other, err := exec.LookPath("gs"); !ok && err == nil {
				r.add(Warn, "gs: %s isn't GitStack's gs (Ghostscript?); %s", config.Collapse(other), t.why)
				continue
			}
		}
		switch {
		case ok:
			r.add(OK, "%s: %s", t.name, config.Collapse(p))
		case t.required:
			r.add(Fail, "%s: not installed (%s)", t.name, orDefault(t.why, "install it"))
		default:
			r.add(Warn, "%s: not installed (%s)", t.name, t.why)
		}
	}
}

// checkDotsCopies warns when more than one dots is on PATH: the first one
// runs, and an old copy (an earlier go install that went to another folder)
// quietly hides fixes.
func checkDotsCopies(r *Report) {
	copies := dotsCopies(os.Getenv("PATH"))
	if len(copies) < 2 {
		return
	}
	var shown []string
	for _, c := range copies {
		shown = append(shown, config.Collapse(c))
	}
	r.add(Warn, "dots: %d copies on PATH; the first runs: %s (remove the stale ones; go install puts dots in ~/go/bin)",
		len(copies), strings.Join(shown, ", "))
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

func checkRepos(cfg config.Config, r *Report) {
	for _, repo := range cfg.Repos() {
		where := config.Collapse(repo.Dir)
		if !run.IsRepo(repo.Dir) {
			if repo.Private {
				r.add(Warn, "%s: not cloned at %s (dots init adds it)", repo.Name, where)
			} else {
				r.add(Fail, "%s: not cloned at %s (run dots init)", repo.Name, where)
			}
			continue
		}
		branch, def := run.CurrentBranch(repo.Dir), run.DefaultBranch(repo.Dir)
		switch {
		case branch == "":
			r.add(Warn, "%s: HEAD is detached (dots update won't fast-forward it)", repo.Name)
		case def != "" && branch != def:
			r.add(Warn, "%s: on branch %s, not %s (dots update won't fast-forward it)", repo.Name, branch, def)
		default:
			r.add(OK, "%s: cloned at %s, on %s", repo.Name, where, branch)
		}
		dirty, err := run.Dirty(repo.Dir)
		switch {
		case err != nil:
			r.add(Warn, "%s: git status failed: %v", repo.Name, err)
		case dirty != "":
			n := len(strings.Split(dirty, "\n"))
			r.add(Warn, "%s: %d uncommitted change(s) (see dots status)", repo.Name, n)
		default:
			r.add(OK, "%s: clean", repo.Name)
		}
	}
}

func checkBehind(cfg config.Config, r *Report) {
	for _, b := range behind.Counts(cfg) {
		switch {
		case !b.OK:
			// not cloned (reported above) or no upstream
		case b.Behind > 0:
			r.add(Warn, "%s: %d commit(s) behind its upstream (run dots update)", b.Name, b.Behind)
		default:
			r.add(OK, "%s: up to date with the last fetch", b.Name)
		}
	}
	age, ok := fetch.StampAge()
	switch {
	case !ok:
		r.add(Warn, "fetch: never fetched by dots (dots fetch, or wait for the shell's daily fetch)")
	case age > 7*24*time.Hour:
		r.add(Warn, "fetch: last fetch was %d days ago (dots fetch)", int(age.Hours()/24))
	default:
		r.add(OK, "fetch: last fetch %s ago", age.Round(time.Minute))
	}
}

// checkLinks looks for broken symlinks into the repos at the top of $HOME and
// in ~/.config, ~/.claude and ~/.agents (a few levels deep).
func checkLinks(cfg config.Config, r *Report) {
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	home := config.Home()
	var broken []string
	consider := func(p string) {
		dest, err := fsx.LinkDest(p)
		if err != nil || !repos.Contains(dest) {
			return
		}
		if _, err := os.Stat(p); err != nil {
			broken = append(broken, config.Collapse(p))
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
		r.add(OK, "links: no broken links into the repos")
		return
	}
	r.add(Warn, "links: %d broken link(s) into the repos: %s", len(broken), list(broken, 5))
}

func list(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:max], ", ") + fmt.Sprintf(" and %d more", len(items)-max)
}

// checkPlan runs the safe-apply plan (no changes) and reports skips.
// skipAdvice is what to do about skipped targets: adopt for a git or ssh
// config, else move it aside or force it.
func skipAdvice(skips []string) string {
	for _, s := range skips {
		if _, ok := apply.AdoptableFor(s); ok {
			return "dots adopt <path> keeps a git or ssh config's settings; otherwise move it aside or dots apply --force <path>"
		}
	}
	return "move aside or dots apply --force <path>"
}

func checkPlan(cfg config.Config, r *Report) {
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	for _, repo := range cfg.Repos() {
		c := apply.NewChezmoi(cfg, repo, false)
		if err := c.Ready(); err != nil {
			if run.IsRepo(repo.Dir) {
				r.add(Warn, "%s apply: %v", repo.Name, err)
			}
			continue
		}
		plan, err := apply.MakePlan(c, repos, nil)
		if err != nil {
			r.add(Fail, "%s apply: can't make a plan: %v", repo.Name, err)
			continue
		}
		var skips []string
		for _, s := range plan.Skips {
			skips = append(skips, config.Collapse(s))
		}
		changes, _ := plan.Counts()
		switch {
		case len(skips) > 0:
			r.add(Warn, "%s apply: %d target(s) skipped because something else is there: %s (%s)",
				repo.Name, len(skips), list(skips, 5), skipAdvice(plan.Skips))
		case changes > 0:
			r.add(Warn, "%s apply: %d change(s) not applied yet (dots apply)", repo.Name, changes)
		default:
			r.add(OK, "%s apply: nothing skipped", repo.Name)
		}
	}
}

// checkLeftovers warns about links into either clone that neither chezmoi
// source manages: leftovers from the old install scripts, which point at
// legacy repo files that go away when those scripts are retired.
func checkLeftovers(cfg config.Config, r *Report) {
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
			r.add(Warn, "leftover links: can't list what %s manages: %v", repo.Name, err)
			return
		}
		for t := range m {
			managed[t] = true
		}
	}
	links := leftoverLinks(config.Home(), fsx.NewRepos(cfg.RepoDirs()...), managed)
	if len(links) == 0 {
		r.add(OK, "leftover links: none (every link into the repos is managed)")
		return
	}
	for _, l := range links {
		r.add(Warn, "leftover link: %s -> %s: neither source manages it (left by the old install scripts?); "+
			"remove it, or add what it holds to a source", config.Collapse(l[0]), config.Collapse(l[1]))
	}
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

func checkMise(r *Report) {
	if !run.Has("mise") {
		return
	}
	out, err := short.Output("mise", "doctor")
	if err == nil {
		r.add(OK, "mise doctor: no problems")
		return
	}
	problems := miseProblems(out)
	if len(problems) == 0 {
		r.add(Warn, "mise doctor: failed: %v", firstLine(err.Error()))
		return
	}
	r.add(Warn, "mise doctor: %s", strings.Join(problems, "; "))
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

func checkSSHAgent(r *Report) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		r.add(Warn, "ssh agent: SSH_AUTH_SOCK isn't set")
		return
	}
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		r.add(Fail, "ssh agent: SSH_AUTH_SOCK=%s but no agent answers there", config.Collapse(sock))
		return
	}
	conn.Close()
	if !run.Has("ssh-add") {
		r.add(OK, "ssh agent: %s answers", config.Collapse(sock))
		return
	}
	_, err = short.Output("ssh-add", "-l")
	switch run.ExitCode(err) {
	case -1, 0:
		if err == nil {
			r.add(OK, "ssh agent: %s has keys loaded", config.Collapse(sock))
		} else {
			r.add(Warn, "ssh agent: ssh-add -l failed: %v", firstLine(err.Error()))
		}
	case 1:
		// Normal with key files in ~/.ssh: ssh reads them itself.
		r.add(OK, "ssh agent: %s answers (no keys in it; ssh uses the key files in ~/.ssh, and dots sec ssh-add loads 1Password ones)", config.Collapse(sock))
	default:
		r.add(Fail, "ssh agent: %s doesn't answer ssh-add", config.Collapse(sock))
	}
}

// checkSigning asks git for the values it uses: plain git config --get from
// $HOME, which reads every config file and follows includes. --global would
// read only ~/.gitconfig whenever that exists, even empty, and miss
// ~/.config/git/config.
func checkSigning(r *Report) {
	get := func(k string) string {
		v, _ := run.Git(config.Home(), "config", "--get", k)
		return v
	}
	format, key, sign := get("gpg.format"), get("user.signingkey"), get("commit.gpgsign")
	switch {
	case key == "":
		r.add(Warn, "git signing: user.signingkey isn't set")
	case sign != "true":
		r.add(Warn, "git signing: a key is set but commit.gpgsign isn't true")
	case format != "ssh":
		r.add(Warn, "git signing: gpg.format is %q, not ssh", format)
	default:
		r.add(OK, "git signing: ssh signing on")
	}
}

// checkGitconfigOverrides: git reads ~/.gitconfig after ~/.config/git/config,
// so a key set in both takes ~/.gitconfig's value, and an include there loads
// last of all. ~/.gitconfig is left to tools (gs, gh, gcloud) by design, but
// identity, signing or pull settings carried over from before dots would win
// silently over the managed ones.
func checkGitconfigOverrides(r *Report) {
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
		r.add(OK, "git: ~/.gitconfig overrides no managed setting")
		return
	}
	r.add(Warn, "git: ~/.gitconfig sets %s, which win over the managed config (git reads ~/.gitconfig last); move what you want to keep to ~/.config/git/local.gitconfig and remove it there",
		strings.Join(over, ", "))
}

// checkIdentities checks each per-org identity in ~/.config/git/orgs.gitconfig
// (the private repo writes it) the way git applies it: in a throwaway repo
// where the includeIf condition holds, plain git config --get must give the
// identity file's email, signing key and ssh command. Anything git loads
// later (a [user] in ~/.gitconfig, an older include) wins over the identity,
// and the org's repos then commit as someone else without a word.
func checkIdentities(r *Report) {
	home := config.Home()
	orgs := filepath.Join(home, ".config", "git", "orgs.gitconfig")
	if _, err := os.Stat(orgs); err != nil {
		return
	}
	out, err := short.In(home).Output("git", "config", "--file", orgs, "-z", "--get-regexp", `^includeif\.`)
	if err != nil && run.ExitCode(err) != 1 { // 1: no includeIf at all
		r.add(Warn, "git identities: can't read %s: %v", config.Collapse(orgs), firstLine(err.Error()))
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
	n := 0
	for _, entry := range strings.Split(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		if !strings.HasSuffix(key, ".path") || len(key) <= len("includeif..path") {
			continue
		}
		n++
		cond := key[len("includeif.") : len(key)-len(".path")]
		file := config.Expand(value)
		if !filepath.IsAbs(file) {
			file = filepath.Join(filepath.Dir(orgs), file)
		}
		checkIdentity(r, strings.TrimSuffix(filepath.Base(file), ".gitconfig"), cond, file, registered)
	}
	if n == 0 {
		r.add(OK, "git identities: %s has no per-org identities", config.Collapse(orgs))
	}
}

// identityKeys are the settings an identity sets and a repo must end up with.
var identityKeys = []string{"user.email", "user.signingkey", "core.sshCommand"}

func checkIdentity(r *Report, id, cond, file string, registered func(pub string) (bool, bool)) {
	label := fmt.Sprintf("git identity %s (%s)", id, cond)
	if _, err := os.Stat(file); err != nil {
		r.add(Warn, "%s: %s doesn't exist", label, config.Collapse(file))
		return
	}
	want := gitValues(config.Home(), "--file", file, "--includes")
	dir, done, skip, err := conditionRepo(cond)
	switch {
	case err != nil:
		r.add(Warn, "%s: can't make a repo to check it in: %v", label, firstLine(err.Error()))
		return
	case skip != "":
		r.add(OK, "%s: %s", label, skip)
		return
	}
	got := gitValues(dir)
	done()

	email, key, ssh := want["user.email"], want["user.signingkey"], want["core.sshCommand"]
	var problems []string
	switch {
	case email == "":
		problems = append(problems, config.Collapse(file)+" sets no user.email")
	case got["user.email"] != email:
		problems = append(problems, fmt.Sprintf("commits use %s, not %s: something git loads later wins (git config --show-origin --get-all user.email inside such a repo shows what)",
			orDefault(got["user.email"], "no email"), email))
	}
	if got["user.signingkey"] != key {
		problems = append(problems, fmt.Sprintf("user.signingkey is %s, not %s", showKey(got["user.signingkey"]), showKey(key)))
	}
	if got["core.sshCommand"] != ssh {
		problems = append(problems, fmt.Sprintf("core.sshCommand is %q, not %q", got["core.sshCommand"], ssh))
	}
	if strings.HasPrefix(key, "~/") || filepath.IsAbs(key) {
		path := config.Expand(key)
		if _, err := os.Stat(path); err != nil {
			problems = append(problems, fmt.Sprintf("signing key %s doesn't exist", config.Collapse(path)))
		} else if pubPath, pub := publicKey(path); pub != "" {
			if yes, known := registered(pub); known && !yes {
				problems = append(problems, fmt.Sprintf("%s not registered on GitHub as a signing key: gh ssh-key add %s --type signing", config.Collapse(pubPath), config.Collapse(pubPath)))
			}
		}
	}
	if len(problems) > 0 {
		r.add(Warn, "%s: %s", label, strings.Join(problems, "; "))
		return
	}
	r.add(OK, "%s: %s, signing key %s", label, email, showKey(key))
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
			return "", nil, "skipped, can only check a gitdir:<folder>/ condition", nil
		}
		// git matches gitdir against the repo's real path, so a repo made
		// through a symlinked folder must be made at the real one.
		parent, err = filepath.EvalSymlinks(config.Expand(pat))
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil, "no " + config.Collapse(strings.TrimSuffix(config.Expand(pat), "/")) + " here", nil
		}
		if err != nil {
			return "", nil, "", err
		}
	case strings.HasPrefix(cond, "hasconfig:remote.*.url:"):
		pat := strings.TrimPrefix(cond, "hasconfig:remote.*.url:")
		url = strings.ReplaceAll(strings.ReplaceAll(pat, "**", "dots-doctor/check"), "*", "x")
		parent = os.TempDir()
	default:
		return "", nil, "skipped, can't check this kind of condition", nil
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
		return "default"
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

func checkOp(r *Report) {
	if !run.Has("op") {
		return
	}
	if _, err := short.Output("op", "whoami"); err != nil {
		// Not a problem: nothing needs 1Password until dots sec reads a secret.
		r.add(OK, "1Password: op isn't signed in now (dots sec signs in when it needs a secret)")
		return
	}
	r.add(OK, "1Password: op is signed in")
}

func checkCorpLinks(cfg config.Config, r *Report) {
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	var missing []string
	for _, l := range apply.CorpLinks(cfg.PublicDir) {
		if res, err := repos.Link(l.Source, l.Target, true); err != nil || res != fsx.Unchanged {
			missing = append(missing, config.Collapse(l.Target))
		}
	}
	if len(missing) == 0 {
		r.add(OK, "corp links: all in place")
		return
	}
	r.add(Warn, "corp links: not in place: %s (dots apply)", list(missing, 5))
}
