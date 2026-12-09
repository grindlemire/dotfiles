// Package fetch implements `dots fetch`: fetch both repos quietly and write
// the fetch stamp the behind reminder reads. See ../../CONTRACT.md.
package fetch

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots fetch", flag.ContinueOnError)
	bg := fs.Bool("background", false, "fetch in a detached process and return at once")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: dots fetch [--background]")
		return 2
	}
	if *bg {
		if err := Background(); err != nil {
			fmt.Fprintln(os.Stderr, "dots fetch:", err)
			return 1
		}
		return 0
	}
	cfg, _, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "dots fetch:", err)
		return 1
	}
	if err := All(cfg, os.Stderr); err != nil {
		return 1
	}
	return 0
}

// All runs `git fetch --quiet` in each cloned repo, then writes the stamp.
// Failures are reported to errOut; the stamp is written anyway so a machine
// without network doesn't retry at every shell start.
func All(cfg config.Config, errOut io.Writer) error {
	var firstErr error
	p := ui.New(errOut)
	for _, repo := range cfg.Repos() {
		if !run.IsRepo(repo.Dir) {
			continue
		}
		r := run.Runner{Dir: repo.Dir, Env: []string{"GIT_TERMINAL_PROMPT=0"}}
		if _, err := r.Output("git", "fetch", "--quiet"); err != nil {
			if firstErr == nil {
				p.Group("Repos")
			}
			p.Fail("couldn't fetch %s", repo.Name)
			p.Detail("%v", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	if err := WriteStamp(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// WriteStamp records that a fetch just happened.
func WriteStamp() error {
	p := config.FetchStamp()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
}

// StampAge is how long ago the last fetch was; ok is false if never.
func StampAge() (age time.Duration, ok bool) {
	fi, err := os.Stat(config.FetchStamp())
	if err != nil {
		return 0, false
	}
	return time.Since(fi.ModTime()), true
}

// Background starts `dots fetch` in its own session, detached from the
// terminal, with output discarded, and returns without waiting.
func Background() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	devnull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer devnull.Close()
	cmd := exec.Command(exe, "fetch")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = devnull, devnull, devnull
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.SysProcAttr = detachAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
