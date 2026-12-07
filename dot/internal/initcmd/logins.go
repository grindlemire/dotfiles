package initcmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
)

type login struct {
	tool string
	how  string      // what to run to log in
	ok   func() bool // already logged in?
}

var logins = []login{
	{"gh", "gh auth login", func() bool { return quick("gh", "auth", "status", "--hostname", "github.com") }},
	{"gs", "gs login", gsLoggedIn},
	{"op", "open the 1Password app and turn on its CLI integration, or op signin", func() bool { return quick("op", "whoami") }},
	{"claude", "run claude and log in", claudeLoggedIn},
}

// gsLoggedIn asks GitStack's gs (never Ghostscript, which may wait at its
// prompt).
func gsLoggedIn() bool {
	p, ok := run.GitStack()
	return ok && quick(p, "whoami")
}

func quick(name string, args ...string) bool {
	return run.Runner{Timeout: 10 * time.Second}.Quiet(name, args...)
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

// printLogins prints the checklist of logins dots doesn't do itself.
func printLogins() {
	for _, l := range logins {
		switch {
		case !run.Has(l.tool):
			fmt.Printf("  [ ] %-7s not installed yet (mise install, or dots update)\n", l.tool)
		case l.ok():
			fmt.Printf("  [x] %-7s logged in\n", l.tool)
		default:
			fmt.Printf("  [ ] %-7s %s\n", l.tool, l.how)
		}
	}
}
