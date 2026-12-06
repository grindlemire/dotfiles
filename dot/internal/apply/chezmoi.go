package apply

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
)

// Chezmoi runs chezmoi for one source as the contract says:
// chezmoi --source <repo> --config <cfg> [--persistent-state <state>] <verb>.
type Chezmoi struct {
	Repo config.Repo
	Env  []string // DOT_* variables for chezmoi and its scripts
}

// NewChezmoi returns the runner for repo with the contract's environment.
func NewChezmoi(cfg config.Config, repo config.Repo, yes bool) Chezmoi {
	return Chezmoi{Repo: repo, Env: Env(cfg, yes)}
}

// Env is the environment dots sets for chezmoi and its scripts.
func Env(cfg config.Config, yes bool) []string {
	env := []string{
		"DOT_PUBLIC_DIR=" + cfg.PublicDir,
		"DOT_PRIVATE_DIR=" + cfg.PrivateDir,
		"DOT_PROFILE=" + cfg.Profile,
	}
	if yes {
		env = append(env, "DOT_YES=1")
	}
	if SkipTools() {
		env = append(env, "DOTS_SKIP_TOOLS=1")
	}
	return env
}

// SkipTools reports whether DOTS_SKIP_TOOLS=1 is set: chezmoi's scripts then
// skip package and mise installs, and dots update skips mise install. Tests
// use it to keep a full setup from installing every tool.
func SkipTools() bool {
	return os.Getenv("DOTS_SKIP_TOOLS") == "1"
}

// Args puts the source, config and state flags before args.
func (c Chezmoi) Args(args ...string) []string {
	a := []string{"--source", c.Repo.Dir, "--config", c.Repo.ChezmoiConfig}
	if c.Repo.ChezmoiState != "" {
		a = append(a, "--persistent-state", c.Repo.ChezmoiState)
	}
	return append(a, args...)
}

// Runner is a run.Runner carrying the chezmoi environment.
func (c Chezmoi) Runner() run.Runner {
	return run.Runner{Env: c.Env}
}

// Output runs a chezmoi command that only reads and returns its output.
func (c Chezmoi) Output(args ...string) (string, error) {
	return c.Runner().Output("chezmoi", c.Args(args...)...)
}

// Stream runs a chezmoi command attached to the terminal.
func (c Chezmoi) Stream(args ...string) error {
	return c.Runner().Interactive("chezmoi", c.Args(args...)...)
}

// Ready says why chezmoi can't run for this source yet, or nil.
func (c Chezmoi) Ready() error {
	if !run.Has("chezmoi") {
		return fmt.Errorf("chezmoi isn't installed; run dots init")
	}
	if fi, err := os.Stat(c.Repo.Dir); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s isn't cloned at %s; run dots init", c.Repo.Name, config.Collapse(c.Repo.Dir))
	}
	if _, err := os.Stat(c.Repo.ChezmoiConfig); err != nil {
		return fmt.Errorf("%s has no chezmoi config at %s; run dots init", c.Repo.Name, config.Collapse(c.Repo.ChezmoiConfig))
	}
	return nil
}

// Managed is one entry chezmoi manages.
type Managed struct {
	Target string // absolute target path
	Source string // absolute source path
}

// Managed lists every entry the source manages (files, dirs, symlinks,
// scripts), keyed by absolute target path.
func (c Chezmoi) Managed() (map[string]Managed, error) {
	out, err := c.Output("managed", "--include", "all", "--path-style", "all", "--format", "json")
	if err != nil {
		return nil, err
	}
	var raw map[string]struct {
		Absolute       string `json:"absolute"`
		SourceAbsolute string `json:"sourceAbsolute"`
	}
	if out == "" {
		return map[string]Managed{}, nil
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, fmt.Errorf("chezmoi managed: %w", err)
	}
	m := make(map[string]Managed, len(raw))
	for _, v := range raw {
		m[v.Absolute] = Managed{Target: v.Absolute, Source: v.SourceAbsolute}
	}
	return m, nil
}

// StatusLine is one line of `chezmoi status`.
type StatusLine struct {
	Last   byte // first column: change since chezmoi last wrote the target
	Next   byte // second column: what apply will do (A, D, M, R or space)
	Target string
}

// Status runs `chezmoi status` with absolute paths.
func (c Chezmoi) Status() ([]StatusLine, error) {
	out, err := c.Runner().Raw("chezmoi", c.Args("status", "--path-style", "absolute")...)
	if err != nil {
		return nil, err
	}
	return parseStatus(out), nil
}

func parseStatus(out string) []StatusLine {
	var lines []StatusLine
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimRight(l, "\r")
		if len(l) < 4 || l[2] != ' ' {
			continue
		}
		lines = append(lines, StatusLine{Last: l[0], Next: l[1], Target: l[3:]})
	}
	return lines
}

// EntryState is chezmoi's record of what it last wrote at a target (its
// persistent entryState bucket).
type EntryState struct {
	Type           string `json:"type"`           // file, symlink, dir, ...
	ContentsSHA256 string `json:"contentsSHA256"` // file contents, or the link's destination as written
}

// Written returns chezmoi's records of the targets it has written, keyed by
// absolute target path.
func (c Chezmoi) Written() (map[string]EntryState, error) {
	out, err := c.Output("state", "dump", "--format", "json")
	if err != nil {
		return nil, err
	}
	return parseWritten(out)
}

func parseWritten(out string) (map[string]EntryState, error) {
	var dump struct {
		EntryState map[string]EntryState `json:"entryState"`
	}
	if err := json.Unmarshal([]byte(out), &dump); err != nil {
		return nil, fmt.Errorf("chezmoi state dump: %w", err)
	}
	if dump.EntryState == nil {
		return map[string]EntryState{}, nil
	}
	return dump.EntryState, nil
}
