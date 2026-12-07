package initcmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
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
	{"claude", "run claude and log in", func() (bool, error) { return claudeLoggedIn(), nil }},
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

// printLogins prints the checklist of logins dots doesn't do itself. The
// checks run at once, each for at most loginTimeout, so the list comes out
// within seconds even when a tool hangs; one that couldn't tell is marked ?.
func printLogins() {
	lines := make([]string, len(logins))
	var wg sync.WaitGroup
	for i, l := range logins {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lines[i] = loginLine(l)
		}()
	}
	wg.Wait()
	for _, l := range lines {
		fmt.Println(l)
	}
}

func loginLine(l login) string {
	if !run.Has(l.tool) {
		return fmt.Sprintf("  [ ] %-7s not installed yet (mise install, or dots update)", l.tool)
	}
	in, err := l.ok()
	switch {
	case err != nil:
		return fmt.Sprintf("  [?] %-7s couldn't tell (the check took over %s); if not logged in: %s", l.tool, loginTimeout, l.how)
	case in:
		return fmt.Sprintf("  [x] %-7s logged in", l.tool)
	default:
		return fmt.Sprintf("  [ ] %-7s %s", l.tool, l.how)
	}
}
