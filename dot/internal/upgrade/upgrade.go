// Package upgrade implements `dots upgrade`: upgrade the tools mise manages,
// then say which it upgraded and which are still outdated. See
// ../../CONTRACT.md.
package upgrade

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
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
	p := ui.New(os.Stdout)
	p.Group("Tools")
	if cfg.Profile == "corp" {
		p.Info("nothing to upgrade: dots installs no tools on a corp machine")
		return 0
	}
	if !run.Has("mise") {
		fmt.Fprintln(os.Stderr, "dots upgrade: mise isn't installed; run dots init")
		return 1
	}
	before := outdated()
	if len(before) > 0 {
		// mise runs quietly, so say what's happening before the wait.
		p.Info("upgrading %d, this can take a few minutes: %s", len(before), ui.List(before, 6))
	}
	code := 0
	// mise asks nothing: its output is shown only when it fails.
	var log bytes.Buffer
	if err := (run.Runner{Out: &log, Err: &log}).Stream("mise", "upgrade"); err != nil {
		p.Fail("upgrading the tools failed")
		for _, l := range strings.Split(strings.TrimSpace(log.String()), "\n") {
			p.Detail("%s", l)
		}
		p.Fix("mise upgrade")
		code = 1
	}
	after, err := run.Output("mise", "ls", "--outdated")
	if err != nil {
		p.Fail("couldn't list the tools still outdated")
		p.Detail("%v", err)
		p.Summary("")
		return 1
	}
	still := names(after)
	var upgraded []string
	for _, n := range before {
		if !slices.Contains(still, n) {
			upgraded = append(upgraded, n)
		}
	}
	switch {
	case code != 0:
	case len(upgraded) > 0:
		p.OK("upgraded %d: %s", len(upgraded), ui.List(upgraded, 6))
	case len(still) == 0:
		p.OK("all up to date")
	}
	if len(still) > 0 {
		// Usually pinned to an older version on purpose: no fix to offer.
		p.Info("%d still on an older version, usually pinned on purpose: %s", len(still), ui.List(still, 6))
	}
	if code == 0 {
		p.Summary("Done.")
	} else {
		p.Summary("")
	}
	return code
}

// outdated names the tools mise would upgrade, or none if it can't tell.
func outdated() []string {
	out, err := run.Output("mise", "ls", "--outdated")
	if err != nil {
		return nil
	}
	return names(out)
}

// names takes the tool name from each line of mise ls --outdated.
func names(out string) []string {
	var n []string
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) > 0 && !slices.Contains(n, f[0]) {
			n = append(n, f[0])
		}
	}
	return n
}
