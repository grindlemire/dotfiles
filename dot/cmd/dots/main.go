// Command dots sets up and maintains a machine from the public and private
// dotfiles repos. See ../../CONTRACT.md for the interfaces it relies on.
package main

import (
	"fmt"
	"os"
	"runtime/debug"
	"sort"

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
	"init":      {initcmd.Main, "set up this machine (public repo, then private, then logins)"},
	"apply":     {apply.Main, "apply both repos to this machine, never overwriting what dots didn't put there"},
	"update":    {update.Main, "fetch both repos, apply them and install new tools"},
	"upgrade":   {upgrade.Main, "upgrade tools pinned to latest"},
	"add":       {add.Main, "start managing a file, in the public or private repo"},
	"adopt":     {adopt.Main, "take over a git or ssh config that was here before dots, keeping its settings"},
	"check":     {check.Main, "leak check, secret scan and placement check"},
	"status":    {status.Main, "what changed in either repo and isn't committed or applied"},
	"unmanaged": {unmanaged.Main, "config in $HOME that neither repo manages"},
	"doctor":    {doctor.Main, "what is broken, not logged in, or behind"},
	"behind":    {behind.Main, "say whether this machine's repos are behind (no network)"},
	"fetch":     {fetch.Main, "fetch both repos (used by the behind reminder)"},
	"sec":       {sec.Main, "read secrets from 1Password: Touch ID, the laptop relay, or the password"},
	"relay":     {relay.Main, "serve secrets to your other devices over the tailnet (laptop only)"},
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
		fmt.Fprintf(os.Stderr, "dots: unknown command %q\n\n", args[0])
		usage()
		return 2
	}
	return cmd.run(args[1:])
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: dots <command> [flags]\n\ncommands:")
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(os.Stderr, "  %-10s %s\n", n, commands[n].help)
	}
	fmt.Fprintf(os.Stderr, "  %-10s %s\n", "version", "print the version")
}
