// Package initcmd implements `dots init`: set up this machine from the public
// repo, then the private one, then show the login checklist. Running it again
// is safe: an existing clone is fetched and fast-forwarded only when it is
// clean and on its default branch, and the apply is the safe apply.
// See ../../CONTRACT.md.
package initcmd

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

type options struct {
	user          string
	profile       string
	gui           optBool
	yes           bool
	noPrivate     bool
	publicRemote  string
	privateRemote string
	dryRun        bool
	verbose       bool
	force         bool

	ui *ui.Printer // see out
}

// out is where init prints, made on first use so that tests capturing
// os.Stdout see it.
func (o *options) out() *ui.Printer {
	if o.ui == nil {
		o.ui = ui.New(os.Stdout)
	}
	return o.ui
}

// askLine lays a question out like the other lines: a ? in the mark column.
// run.Confirm adds the [y/N] hint.
func askLine(q string) string {
	var b strings.Builder
	ui.New(&b).Line(ui.Ask, "%s", q)
	return strings.TrimSuffix(b.String(), "\n")
}

// optBool is a bool flag that knows whether it was given.
type optBool struct {
	set, val bool
}

func (b *optBool) String() string {
	if !b.set {
		return "guess"
	}
	return strconv.FormatBool(b.val)
}

func (b *optBool) Set(s string) error {
	v, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	b.set, b.val = true, v
	return nil
}

func (b *optBool) IsBoolFlag() bool { return true }

func parse(args []string) (*options, error) {
	o := &options{}
	fs := flag.NewFlagSet("dots init", flag.ContinueOnError)
	fs.StringVar(&o.profile, "profile", "", "full (default) or corp")
	fs.Var(&o.gui, "gui", "this machine has a desktop: true or false (default: guess)")
	fs.BoolVar(&o.yes, "yes", false, "never prompt: accept defaults, allow non-interactive package installs, skip logins")
	fs.BoolVar(&o.noPrivate, "no-private", false, "don't clone or apply the private repo")
	fs.StringVar(&o.publicRemote, "public-remote", "", "clone the public repo from this URL")
	fs.StringVar(&o.privateRemote, "private-remote", "", "clone the private repo from this URL")
	fs.BoolVar(&o.dryRun, "dry-run", false, "print what would happen and change nothing")
	fs.BoolVar(&o.verbose, "v", false, "name every file; with --dry-run, also show each file's changes")
	fs.BoolVar(&o.force, "force", false, "move aside a chezmoi config that belongs to another chezmoi source (to *.before-dots) instead of stopping")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: dots init [user] [--profile full|corp] [--gui=true|false] [--yes] [--no-private] [--public-remote URL] [--private-remote URL] [--dry-run] [-v] [--force]")
		fs.PrintDefaults()
	}
	// The user may come before or after the flags.
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	rest := fs.Args()
	if len(rest) > 0 {
		o.user = rest[0]
		if err := fs.Parse(rest[1:]); err != nil {
			return nil, err
		}
		if fs.NArg() > 0 {
			return nil, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
	}
	if o.profile != "" && o.profile != "full" && o.profile != "corp" {
		return nil, fmt.Errorf("--profile must be full or corp, not %q", o.profile)
	}
	return o, nil
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	o, err := parse(args)
	if err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		fmt.Fprintln(os.Stderr, "dots init:", err)
		return 2
	}
	cfg, err := resolveConfig(o)
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots init:", err)
		return 1
	}
	var res apply.Result
	if cfg.Profile == "corp" {
		res, err = initCorp(o, cfg)
	} else {
		res, err = initFull(o, cfg)
	}
	if err != nil {
		o.out().Summary("")
		fmt.Fprintln(os.Stderr, "dots init:", err)
		return 1
	}
	o.out().Summary(apply.Done(o.dryRun, res.ShellChanged))
	return 0
}

// resolveConfig merges the existing config (if any), the user argument and
// the flags.
func resolveConfig(o *options) (config.Config, error) {
	cfg, exists, err := config.Load()
	if err != nil {
		return cfg, err
	}
	wasCorp := exists && cfg.Profile == "corp"
	if !exists {
		cfg = config.Defaults(o.user)
	} else if o.user != "" && o.user != cfg.User {
		d := config.Defaults(o.user)
		cfg.User, cfg.PublicRemote, cfg.PrivateRemote = d.User, d.PublicRemote, d.PrivateRemote
	}
	if o.profile != "" {
		cfg.Profile = o.profile
	}
	if cfg.Profile == "corp" && !wasCorp && o.publicRemote == "" {
		// Corp clones anonymously from the GitHub mirror by default.
		cfg.PublicRemote = githubURL(cfg.User, "dotfiles")
	}
	if o.publicRemote != "" {
		cfg.PublicRemote = o.publicRemote
	}
	if o.privateRemote != "" {
		cfg.PrivateRemote = o.privateRemote
	}
	return cfg, nil
}

func githubURL(user, repo string) string {
	return "https://github.com/" + user + "/" + repo + ".git"
}

// errReported is returned by a step that has already printed what went wrong.
var errReported = errors.New("reported above")

func initFull(o *options, cfg config.Config) (apply.Result, error) {
	p := o.out()
	// Tools dots downloads go to ~/.local/bin; chezmoi's scripts must find
	// them (mise in particular) before the new shell config puts it on PATH.
	if bin := filepath.Join(config.Home(), ".local", "bin"); !onPath(bin) {
		os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	p.Group("Basics")
	if err := ensureTools(o, "git", "chezmoi", "mise"); err != nil {
		return apply.Result{}, err
	}
	if o.dryRun {
		repos := []config.Repo{cfg.PublicRepo()}
		if !o.noPrivate {
			repos = append(repos, cfg.PrivateRepo())
		}
		defer tempChezmoi(p, repos)()
	}
	gui := guessGUI()
	if o.gui.set {
		gui = o.gui.val
	}

	p.Group("Config")
	if err := saveConfig(o, cfg); err != nil {
		return apply.Result{}, err
	}

	p.Group("Repos")
	if err := clonePublic(o, &cfg); err != nil {
		return apply.Result{}, err
	}
	useRepoHooks(p, "dotfiles", cfg.PublicDir, o.dryRun)

	privateOK := false
	if o.noPrivate {
		p.Info("dotfiles-private skipped (--no-private)")
	} else {
		privateOK = clonePrivate(o, cfg)
	}

	repos := []config.Repo{cfg.PublicRepo()}
	if privateOK {
		repos = append(repos, cfg.PrivateRepo())
	}
	// Files first for every source (offering dots adopt for each), then the
	// scripts: a script may read either source's files, as mise install
	// reads the private mise conf.d.
	files, failed := applySources(o, cfg, repos, gui)
	if len(apply.RunScripts(p, files.Applied, o.dryRun)) > 0 {
		failed = true
	}

	printLogins(p)
	res := apply.Result{ShellChanged: files.ShellChanged()}
	if failed {
		return res, fmt.Errorf("finished with errors (see above); fix them and run dots init again")
	}
	return res, nil
}

// applySources runs chezmoi init and the safe apply of each source's files,
// prints the Files group, then offers dots adopt for the files each source
// skipped. It reports whether anything failed.
func applySources(o *options, cfg config.Config, repos []config.Repo, gui bool) (apply.Files, bool) {
	p := o.out()
	files := apply.Files{DryRun: o.dryRun, Verbose: o.verbose}
	var broken []apply.Chezmoi // ApplyFiles failed: adopt isn't offered
	for _, repo := range repos {
		a, done, err := chezmoiInitApply(o, cfg, repo, gui, &files)
		defer done()
		switch {
		case err != nil:
			files.Fail(repo.Name, err)
			if a.C.Repo.Name != "" {
				broken = append(broken, a.C)
			}
		case a.Plan != nil:
			files.Applied = append(files.Applied, a)
		}
	}
	files.Print(p)
	reposSet := fsx.NewRepos(cfg.RepoDirs()...)
	failed := len(files.Failed) > 0
	for _, a := range files.Applied {
		if offerAdopt(o, a.C, reposSet) != nil {
			failed = true
		}
	}
	for _, c := range broken {
		adoptSkipped(p, c, reposSet, "applying its files failed")
	}
	return files, failed
}

func saveConfig(o *options, cfg config.Config) error {
	if o.dryRun {
		o.out().Info("would write %s (user %s, profile %s)", config.Collapse(config.Path()), cfg.User, cfg.Profile)
		return nil
	}
	if err := config.Save(cfg); err != nil {
		return err
	}
	o.out().OK("wrote %s (user %s, profile %s)", config.Collapse(config.Path()), cfg.User, cfg.Profile)
	return nil
}

// guessGUI: macOS yes; Linux yes when a display is set or Omarchy is here.
func guessGUI() bool {
	switch runtime.GOOS {
	case "darwin":
		return true
	case "linux":
		if os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != "" {
			return true
		}
		_, err := os.Stat(filepath.Join(config.Home(), ".local", "share", "omarchy"))
		return err == nil
	}
	return false
}

// chezmoiInitApply runs chezmoi init for the source (generating its config
// from .chezmoi.toml.tmpl, keeping answers already given) and applies its
// files safely. The caller prints them, offers dots adopt for the files it
// skipped and runs the scripts of every source afterwards, through the
// returned Applied (its Plan is nil when there is nothing to show; its C is
// set when ApplyFiles failed, so adopt can say why it isn't offered). A note
// for the Files group goes to files. Under --dry-run chezmoi init writes to
// a copy of the config and state in a temporary folder, so the plan can be
// shown and nothing changes; done removes it, once the plan has been used.
func chezmoiInitApply(o *options, cfg config.Config, repo config.Repo, gui bool, files *apply.Files) (_ apply.Applied, done func(), _ error) {
	none, done := apply.Applied{}, func() {}
	if !run.IsRepo(repo.Dir) {
		if o.dryRun {
			files.Notes = append(files.Notes, repo.Name+" isn't cloned yet, so there is no plan to show for it")
			return none, done, nil
		}
		return none, done, fmt.Errorf("not cloned at %s", config.Collapse(repo.Dir))
	}
	if !run.Has("chezmoi") {
		if o.dryRun {
			files.Notes = append(files.Notes, "can't show the plan for "+repo.Name+" without chezmoi; installing chezmoi is the first change, and a dry run after that shows the rest")
			return none, done, nil
		}
		return none, done, fmt.Errorf("chezmoi isn't installed")
	}
	// The public source shares chezmoi's default config and state: never
	// take them over from another chezmoi setup without --force.
	movedAside := false
	if !repo.Private {
		if err := apply.CheckPublicChezmoi(cfg); err != nil {
			if !o.force {
				return none, done, err
			}
			o.out().Group("Config")
			if err := apply.MovePublicChezmoiAside(o.dryRun, o.out()); err != nil {
				return none, done, err
			}
			movedAside = true
		}
	}
	if o.dryRun {
		tmp, err := os.MkdirTemp("", "dots-init-")
		if err != nil {
			return none, done, err
		}
		done = func() { os.RemoveAll(tmp) } // made by us just now
		if err := dryRunCopies(&repo, tmp, !movedAside); err != nil {
			return none, done, err
		}
	}
	c := apply.NewChezmoi(cfg, repo, o.yes)
	c.Env = append(c.Env, "DOT_GUI="+strconv.FormatBool(gui))
	if err := c.Stream(initArgs(o, cfg, gui, run.StdinIsTerminal())...); err != nil {
		return none, done, fmt.Errorf("chezmoi init: %w", err)
	}
	if !repo.Private && !o.dryRun {
		if err := apply.RecordPublicSource(cfg); err != nil {
			return none, done, fmt.Errorf("recording the source in %s: %w", config.Collapse(repo.ChezmoiConfig), err)
		}
	}
	a, err := apply.ApplyFiles(c, fsx.NewRepos(cfg.RepoDirs()...), nil, o.dryRun)
	if err != nil {
		return apply.Applied{C: c}, done, err
	}
	return a, done, nil
}

// initArgs is the chezmoi init command line. chezmoi may prompt only in a
// real run on a terminal without --yes: a dry run never prompts, so it takes
// the defaults like --yes does.
func initArgs(o *options, cfg config.Config, gui, tty bool) []string {
	args := []string{"init", "--promptBool", "gui=" + strconv.FormatBool(gui), "--promptString", "profile=" + cfg.Profile}
	if o.yes || o.dryRun || !tty {
		args = append(args, "--no-tty", "--promptDefaults")
	}
	return args
}

func initCorp(o *options, cfg config.Config) (apply.Result, error) {
	p := o.out()
	p.Group("Profile")
	p.Info("corp: the public repo only; nothing installed, no chezmoi, no private repo")
	if !run.Has("git") {
		return apply.Result{}, fmt.Errorf("git isn't installed; the corp profile installs nothing, so install git and run dots init --profile corp again")
	}
	p.Group("Repos")
	if err := clonePublic(o, &cfg); err != nil {
		return apply.Result{}, err
	}
	p.Group("Config")
	if err := saveConfig(o, cfg); err != nil {
		return apply.Result{}, err
	}
	if o.dryRun && !run.IsRepo(cfg.PublicDir) {
		p.Group("Files")
		p.Info("would link ~/.zshrc, ~/.config/zsh/*.zsh, ~/.config/git/config")
		return apply.Result{}, nil
	}
	res, err := apply.Corp(cfg, o.dryRun, nil, p)
	if err != nil {
		return res, err
	}
	p.Group("Notes")
	p.Info("work-only shell config (aliases, hosts) goes in ~/.config/zsh/local.zsh: it is sourced if present and never tracked")
	p.Info("git identity is left to this machine: dots links behaviour settings only")
	return res, nil
}
