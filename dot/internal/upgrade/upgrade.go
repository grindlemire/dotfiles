// Package upgrade implements `dots upgrade`: upgrade the tools mise manages,
// then summarize what is still outdated. See ../../CONTRACT.md.
package upgrade

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
)

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots upgrade", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: dots upgrade")
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots upgrade:", err)
		return 1
	}
	if cfg.Profile == "corp" {
		fmt.Println("dots upgrade doesn't apply on a corp machine: dots installs no tools there")
		return 0
	}
	if !run.Has("mise") {
		fmt.Fprintln(os.Stderr, "dots upgrade: mise isn't installed; run dots init")
		return 1
	}
	code := 0
	if err := (run.Runner{}).Stream("mise", "upgrade"); err != nil {
		fmt.Fprintln(os.Stderr, "dots upgrade:", err)
		code = 1
	}
	out, err := run.Output("mise", "ls", "--outdated")
	switch {
	case err != nil:
		fmt.Fprintln(os.Stderr, "dots upgrade: mise ls --outdated:", err)
		code = 1
	case strings.TrimSpace(out) == "":
		fmt.Println("all mise tools are up to date")
	default:
		lines := strings.Split(strings.TrimSpace(out), "\n")
		fmt.Printf("still outdated (%d line(s), usually pinned to an older version on purpose):\n", len(lines))
		for _, l := range lines {
			fmt.Println("  " + l)
		}
	}
	return code
}
