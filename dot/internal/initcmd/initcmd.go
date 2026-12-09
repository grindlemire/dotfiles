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
	force         bool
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
	fs.BoolVar(&o.force, "force", false, "move aside a chezmoi config that belongs to another chezmoi source (to *.before-dots) instead of stopping")
	fs.Usage = func() {
		fmt.Fprintln(fs.Output(), "usage: dots init [user] [--profile full|corp] [--gui=true|false] [--yes] [--no-private] [--public-remote URL] [--private-remote URL] [--dry-run] [--force]")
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
	if cfg.Profile == "corp" {
		err = initCorp(o, cfg)
	} else {
		err = initFull(o, cfg)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots init:", err)
		return 1
	}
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

func step(format string, a ...any) {
	fmt.Printf("\n==> "+format+"\n", a...)
}

func initFull(o *options, cfg config.Config) error {
	// Tools dots downloads go to ~/.local/bin; chezmoi's scripts must find
	// them (mise in particular) before the new shell config puts it on PATH.
	if bin := filepath.Join(config.Home(), ".local", "bin"); !onPath(bin) {
		os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	step("tools: git, chezmoi, mise")
	if err := ensureTools(o, "git", "chezmoi", "mise"); err != nil {
		return err
	}
	gui := guessGUI()
	if o.gui.set {
		gui = o.gui.val
	}

	step("config: %s", config.Collapse(config.Path()))
	if err := saveConfig(o, cfg); err != nil {
		return err
	}

	step("public repo: %s", config.Collapse(cfg.PublicDir))
	if err := clonePublic(o, &cfg); err != nil {
		return err
	}
	useRepoHooks("dotfiles", cfg.PublicDir, o.dryRun)

	privateOK := false
	if o.noPrivate {
		step("private repo: skipped (--no-private)")
	} else {
		step("private repo: %s", config.Collapse(cfg.PrivateDir))
		privateOK = clonePrivate(o, cfg)
	}

	repos := []config.Repo{cfg.PublicRepo()}
	if privateOK {
		repos = append(repos, cfg.PrivateRepo())
	}
	step("chezmoi: init and safe apply (gui=%t)", gui)
	if o.dryRun {
		defer tempChezmoi(repos)()
	}
	// Files first for every source (offering dots adopt for each), then the
	// scripts: a script may read either source's files, as mise install
	// reads the private mise conf.d.
	failed := false
	var applied []apply.Applied
	for _, repo := range repos {
		a, err := chezmoiInitApply(o, cfg, repo, gui)
		if a.Plan != nil {
			applied = append(applied, a)
		}
		if err != nil {
			if err != errReported {
				fmt.Printf("%s: %v\n", repo.Name, err)
				fmt.Printf("%s: nothing applied, so dots adopt isn't offered either; fix the error and run dots init again\n", repo.Name)
			}
			failed = true
		}
	}
	for _, a := range applied {
		if err := a.RunScripts(o.dryRun, os.Stdout); err != nil {
			fmt.Printf("%s: %v\n", a.C.Repo.Name, err)
			failed = true
		}
	}

	step("logins")
	printLogins()
	if failed {
		return fmt.Errorf("finished with errors (see above); fix them and run dots init again")
	}
	return nil
}

func saveConfig(o *options, cfg config.Config) error {
	if o.dryRun {
		fmt.Printf("would write %s (user %s, profile %s)\n", config.Collapse(config.Path()), cfg.User, cfg.Profile)
		return nil
	}
	if err := config.Save(cfg); err != nil {
		return err
	}
	fmt.Printf("wrote %s\n", config.Collapse(config.Path()))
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
// from .chezmoi.toml.tmpl, keeping answers already given), applies its files
// safely and offers dots adopt for the files it skipped. The caller runs the
// scripts of every source afterwards, through the returned Applied (its Plan
// is nil when there is nothing to run). Under --dry-run chezmoi init writes
// to a copy of the config and state in a temporary folder, so the plan can be
// shown and nothing changes.
func chezmoiInitApply(o *options, cfg config.Config, repo config.Repo, gui bool) (apply.Applied, error) {
	if !run.IsRepo(repo.Dir) {
		if o.dryRun {
			fmt.Printf("%s: not cloned yet; can't show the plan\n", repo.Name)
			return apply.Applied{}, nil
		}
		return apply.Applied{}, fmt.Errorf("not cloned at %s", config.Collapse(repo.Dir))
	}
	if !run.Has("chezmoi") {
		if o.dryRun {
			fmt.Printf("%s: can't show the plan without chezmoi; installing chezmoi is the first change, and a dry run after that shows the rest\n", repo.Name)
			return apply.Applied{}, nil
		}
		return apply.Applied{}, fmt.Errorf("chezmoi isn't installed")
	}
	// The public source shares chezmoi's default config and state: never
	// take them over from another chezmoi setup without --force.
	movedAside := false
	if !repo.Private {
		if err := apply.CheckPublicChezmoi(cfg); err != nil {
			if !o.force {
				return apply.Applied{}, err
			}
			if err := apply.MovePublicChezmoiAside(o.dryRun, os.Stdout); err != nil {
				return apply.Applied{}, err
			}
			movedAside = true
		}
	}
	if o.dryRun {
		tmp, err := os.MkdirTemp("", "dots-init-")
		if err != nil {
			return apply.Applied{}, err
		}
		defer os.RemoveAll(tmp) // made by us just now
		if err := dryRunCopies(&repo, tmp, !movedAside); err != nil {
			return apply.Applied{}, err
		}
	}
	c := apply.NewChezmoi(cfg, repo, o.yes)
	c.Env = append(c.Env, "DOT_GUI="+strconv.FormatBool(gui))
	if err := c.Stream(initArgs(o, cfg, gui, run.StdinIsTerminal())...); err != nil {
		return apply.Applied{}, fmt.Errorf("chezmoi init: %w", err)
	}
	if !repo.Private && !o.dryRun {
		if err := apply.RecordPublicSource(cfg); err != nil {
			return apply.Applied{}, fmt.Errorf("recording the source in %s: %w", config.Collapse(repo.ChezmoiConfig), err)
		}
	}
	repos := fsx.NewRepos(cfg.RepoDirs()...)
	a, err := apply.ApplyFiles(c, repos, nil, o.dryRun, os.Stdout)
	if err != nil {
		fmt.Printf("%s: %v\n", repo.Name, err)
		adoptSkipped(c, repos, "applying its files failed")
		return apply.Applied{}, errReported
	}
	return a, offerAdopt(o, c, repos)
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

func initCorp(o *options, cfg config.Config) error {
	fmt.Println("corp profile: public repo only, nothing installed, no chezmoi, no private repo")
	if !run.Has("git") {
		return fmt.Errorf("git isn't installed; the corp profile installs nothing, so install git and run dots init --profile corp again")
	}
	step("public repo: %s", config.Collapse(cfg.PublicDir))
	if err := clonePublic(o, &cfg); err != nil {
		return err
	}
	step("config: %s", config.Collapse(config.Path()))
	if err := saveConfig(o, cfg); err != nil {
		return err
	}
	step("links")
	if o.dryRun && !run.IsRepo(cfg.PublicDir) {
		for _, l := range []string{"~/.zshrc", "~/.config/zsh/*.zsh", "~/.config/git/config"} {
			fmt.Println("would link", l)
		}
		return nil
	}
	if _, err := apply.Corp(cfg, o.dryRun, nil, os.Stdout); err != nil {
		return err
	}
	fmt.Println("\nPut work-only shell config (aliases, hosts) in ~/.config/zsh/local.zsh: it is sourced if present and never tracked.")
	fmt.Println("Git identity is left to this machine: dots links behaviour settings only.")
	return nil
}
