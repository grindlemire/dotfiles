// Package behind implements `dots behind`: say whether either repo is behind
// its upstream, from already-fetched refs. It never touches the network and
// runs at every shell start, so it must stay fast. See ../../CONTRACT.md.
package behind

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fetch"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// StaleAfter is how old the fetch stamp may get before a background fetch.
const StaleAfter = 24 * time.Hour

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	fs := flag.NewFlagSet("dots behind", flag.ContinueOnError)
	quiet := fs.Bool("quiet", false, "print only when a repo is behind")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: dots behind [--quiet]")
		return 2
	}
	cfg, _, err := config.Load()
	if err != nil {
		if !*quiet {
			fmt.Fprintln(os.Stderr, "dots behind:", err)
		}
		return 1
	}
	Report(cfg, *quiet, os.Stdout)
	MaybeFetch()
	return 0
}

// Repo is one repo's count.
type Repo struct {
	Name   string
	Behind int
	OK     bool // false: not cloned or no upstream
}

// Counts reads each cloned repo's HEAD..@{u} count, in parallel.
func Counts(cfg config.Config) []Repo {
	repos := cfg.Repos()
	res := make([]Repo, len(repos))
	var wg sync.WaitGroup
	for i, r := range repos {
		res[i].Name = r.Name
		if !run.IsRepo(r.Dir) {
			continue
		}
		wg.Add(1)
		go func(i int, dir string) {
			defer wg.Done()
			res[i].Behind, res[i].OK = run.Behind(dir)
		}(i, r.Dir)
	}
	wg.Wait()
	return res
}

// Report prints a Repos line naming each repo that is behind, with the fix;
// without quiet it also says when none is.
func Report(cfg config.Config, quiet bool, out io.Writer) {
	var behind []string
	for _, r := range Counts(cfg) {
		if r.OK && r.Behind > 0 {
			s := "s"
			if r.Behind == 1 {
				s = ""
			}
			behind = append(behind, fmt.Sprintf("%s %d commit%s behind", r.Name, r.Behind, s))
		}
	}
	p := ui.New(out)
	p.Group("Repos")
	switch {
	case len(behind) > 0:
		p.Warn("%s", strings.Join(behind, ", "))
		p.Fix("dots update")
	case !quiet:
		p.OK("up to date")
	}
}

// MaybeFetch starts `dots fetch --background` when the fetch stamp is missing
// or older than StaleAfter. It refreshes the stamp first so shells started
// at the same moment don't all fetch.
func MaybeFetch() {
	if age, ok := fetch.StampAge(); ok && age < StaleAfter {
		return
	}
	if fetch.WriteStamp() != nil {
		return
	}
	_ = fetch.Background()
}
