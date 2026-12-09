// Command dots sets up and maintains a machine from the public and private
// dotfiles repos. See ../../CONTRACT.md for the interfaces it relies on.
package main

import (
	"fmt"
	"os"
	"runtime/debug"

	"github.com/grindlemire/dotfiles/dot/internal/add"
	"github.com/grindlemire/dotfiles/dot/internal/adopt"
	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/behind"
	"github.com/grindlemire/dotfiles/dot/internal/check"
	"github.com/grindlemire/dotfiles/dot/internal/doctor"
	"github.com/grindlemire/dotfiles/dot/internal/fetch"
	"github.com/grindlemire/dotfiles/dot/internal/initcmd"
	"github.com/grindlemire/dotfiles/dot/internal/relay"
	"github.com/grindlemire/dotfiles/dot/internal/sec"
	"github.com/grindlemire/dotfiles/dot/internal/status"
	"github.com/grindlemire/dotfiles/dot/internal/unmanaged"
	"github.com/grindlemire/dotfiles/dot/internal/update"
	"github.com/grindlemire/dotfiles/dot/internal/upgrade"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

// versionString is the release version, or for a build from a clone (go
// install ./cmd/dots) "dev" with the commit it was built from, plus "-dirty"
// when the clone had uncommitted changes.
func versionString() string {
	if version != "dev" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return version
	}
	var rev string
	dirty := false
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return version
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += "-dirty"
	}
	return version + " (" + rev + ")"
}

type command struct {
	run  func(args []string) int
	help string
}

var commands = map[string]command{
	"init":      {initcmd.Main, "set up this machine: the public repo, then the private one, then logins"},
	"adopt":     {adopt.Main, "take over a git or ssh config that was here before dots, keeping its settings"},
	"update":    {update.Main, "fetch both repos, apply them and install new tools"},
	"apply":     {apply.Main, "apply both repos, never overwriting what dots didn't put there"},
	"status":    {status.Main, "what isn't committed or applied yet, in either repo"},
	"doctor":    {doctor.Main, "what's broken, signed out or behind"},
	"upgrade":   {upgrade.Main, "upgrade the tools that follow their latest release"},
	"add":       {add.Main, "start managing a file, in the public or private repo"},
	"sec":       {sec.Main, "read secrets from 1Password: Touch ID, your laptop's relay, or the password"},
	"relay":     {relay.Main, "serve secrets to your other machines over the tailnet (laptop only)"},
	"check":     {check.Main, "leak check, secret scan and placement check"},
	"unmanaged": {unmanaged.Main, "config in your home folder that neither repo manages"},
	"behind":    {behind.Main, "whether this machine's repos are behind (no network)"},
	"fetch":     {fetch.Main, "fetch both repos (the behind reminder uses it)"},
}

// groups orders the help: every command in commands, once.
var groups = []struct {
	title string
	names []string
}{
	{"Set up", []string{"init", "adopt"}},
	{"Day to day", []string{"update", "apply", "status", "doctor", "upgrade", "add"}},
	{"Secrets", []string{"sec", "relay"}},
	{"Repo tools", []string{"check", "unmanaged", "behind", "fetch", "version"}},
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		usage()
		return 0
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Println("dots", versionString())
		return 0
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(os.Stderr, "dots: there's no %q command (dots --help lists them)\n", args[0])
		return 2
	}
	return cmd.run(args[1:])
}

func usage() {
	fmt.Fprint(os.Stderr, "dots sets up this machine from your dotfiles repos and keeps it in step.\n\nusage: dots <command> [flags]\n")
	for _, g := range groups {
		fmt.Fprintf(os.Stderr, "\n%s\n", g.title)
		for _, n := range g.names {
			help := "print the version"
			if c, ok := commands[n]; ok {
				help = c.help
			}
			fmt.Fprintf(os.Stderr, "  %-10s %s\n", n, help)
		}
	}
	fmt.Fprint(os.Stderr, "\ndots <command> -h shows a command's flags.\n")
}
