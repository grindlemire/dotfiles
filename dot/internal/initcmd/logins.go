package initcmd

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

type login struct {
	tool string
	how  string                            // what to run to log in
	ok   func() (loggedIn bool, err error) // err: couldn't tell (ran out of time)
}

var logins = []login{
	{"gh", "gh auth login", func() (bool, error) { return quick("gh", "auth", "status", "--hostname", "github.com") }},
	{"gs", "gs login", gsLoggedIn},
	{"op", "open the 1Password app and turn on its CLI integration, or op signin", func() (bool, error) { return quick("op", "whoami") }},
	{"claude", "claude, then log in", func() (bool, error) { return claudeLoggedIn(), nil }},
}

// loginTimeout is how long one login check may take.
var loginTimeout = 5 * time.Second

// gsLoggedIn asks GitStack's gs (never Ghostscript, which may wait at its
// prompt).
func gsLoggedIn() (bool, error) {
	p, ok := run.GitStack()
	if !ok {
		return false, nil
	}
	return quick(p, "whoami")
}

// quick runs a login check: stdin on /dev/null, in a process group of its
// own (so a tool that opens the terminal to prompt is stopped instead of
// waiting there), and killed after loginTimeout. It reports ErrTimeout when
// the check couldn't finish.
func quick(name string, args ...string) (bool, error) {
	err := run.Runner{Timeout: loginTimeout, OwnGroup: true, Env: []string{"GH_PROMPT_DISABLED=1"}}.Try(name, args...)
	if errors.Is(err, run.ErrTimeout) {
		return false, err
	}
	return err == nil, nil
}

// claudeLoggedIn: an OAuth account recorded in ~/.claude.json, or an API key
// in the environment. Only key names are read, never values.
func claudeLoggedIn() bool {
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		return true
	}
	data, err := os.ReadFile(filepath.Join(config.Home(), ".claude.json"))
	if err != nil {
		return false
	}
	var keys map[string]json.RawMessage
	if json.Unmarshal(data, &keys) != nil {
		return false
	}
	v, ok := keys["oauthAccount"]
	return ok && string(v) != "null"
}

// printLogins prints the Logins group for the logins dots doesn't do
// itself: one line for those logged in, then a line (and fix) for each that
// isn't. The checks run at once, each for at most loginTimeout, so the group
// comes out within seconds even when a tool hangs.
func printLogins(p *ui.Printer) {
	states := make([]loginState, len(logins))
	var wg sync.WaitGroup
	for i, l := range logins {
		wg.Add(1)
		go func() {
			defer wg.Done()
			states[i] = check(l)
		}()
	}
	wg.Wait()
	p.Group("Logins")
	var in []string
	for i, st := range states {
		if st == loggedIn {
			in = append(in, logins[i].tool)
		}
	}
	if len(in) > 0 {
		p.OK("%s logged in", andList(in))
	}
	for i, st := range states {
		l := logins[i]
		switch st {
		case toolMissing:
			p.Info("%s isn't installed yet (mise install adds it)", l.tool)
		case unknown:
			p.Warn("couldn't tell whether %s is logged in (the check took over %s)", l.tool, loginTimeout)
			p.Fix("%s", l.how)
		case loggedOut:
			p.Warn("%s isn't logged in", l.tool)
			p.Fix("%s", l.how)
		}
	}
}

type loginState int

const (
	loggedIn loginState = iota
	loggedOut
	toolMissing
	unknown // the check ran out of time
)

func check(l login) loginState {
	if !run.Has(l.tool) {
		return toolMissing
	}
	in, err := l.ok()
	switch {
	case err != nil:
		return unknown
	case in:
		return loggedIn
	}
	return loggedOut
}
