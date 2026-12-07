// Package run runs external commands for dots: capturing output, streaming it,
// adding environment variables, and printing instead of running under
// --dry-run.
package run

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/grindlemire/dotfiles/dot/internal/config"
)

// Runner runs commands with shared settings. The zero value runs commands in
// the current folder with the current environment, streaming to os.Stdout and
// os.Stderr.
type Runner struct {
	Dir    string    // working folder; empty for the current one
	Env    []string  // KEY=value pairs added to the environment
	DryRun bool      // Run prints the command instead of running it
	Out    io.Writer // where streamed stdout and dry-run lines go (default os.Stdout)
	Err    io.Writer // where streamed stderr goes (default os.Stderr)
	// Timeout kills the command after this long; zero means no limit.
	Timeout time.Duration
	// OwnGroup runs the command in a process group of its own (Unix), so it
	// can't prompt on the terminal; Timeout then kills the whole group.
	OwnGroup bool
}

// ErrTimeout is Try's error for a command that ran out of time.
var ErrTimeout = errors.New("timed out")

func (r Runner) out() io.Writer {
	if r.Out != nil {
		return r.Out
	}
	return os.Stdout
}

func (r Runner) errw() io.Writer {
	if r.Err != nil {
		return r.Err
	}
	return os.Stderr
}

// With returns a copy of r with more environment variables.
func (r Runner) With(env ...string) Runner {
	r.Env = append(append([]string{}, r.Env...), env...)
	return r
}

// In returns a copy of r that runs commands in dir.
func (r Runner) In(dir string) Runner {
	r.Dir = dir
	return r
}

func (r Runner) cmd(name string, args ...string) (*exec.Cmd, context.CancelFunc) {
	path := name
	if p, ok := Look(name); ok {
		path = p
	}
	ctx, cancel := context.Background(), context.CancelFunc(func() {})
	if r.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
	}
	c := exec.CommandContext(ctx, path, args...)
	c.Dir = r.Dir
	if r.OwnGroup {
		ownGroup(c)
		c.WaitDelay = time.Second // don't wait long on a killed group
	}
	if len(r.Env) > 0 {
		c.Env = append(os.Environ(), r.Env...)
	}
	return c, cancel
}

// Run runs a command that changes something, streaming its output. Under
// DryRun it prints "would run: <command>" and returns nil.
func (r Runner) Run(name string, args ...string) error {
	if r.DryRun {
		fmt.Fprintf(r.out(), "would run: %s\n", Format(name, args...))
		return nil
	}
	return r.Stream(name, args...)
}

// Stream runs a command, streaming its output, even under DryRun. Use it for
// commands that only read, or that take a dry-run flag themselves.
func (r Runner) Stream(name string, args ...string) error {
	c, cancel := r.cmd(name, args...)
	defer cancel()
	c.Stdout = r.out()
	c.Stderr = r.errw()
	return wrap(name, args, c.Run(), nil)
}

// Interactive runs a command attached to the terminal (stdin included), for
// commands that may prompt, such as `gh auth login` or `sudo`. Under DryRun
// it only prints the command.
func (r Runner) Interactive(name string, args ...string) error {
	if r.DryRun {
		fmt.Fprintf(r.out(), "would run: %s\n", Format(name, args...))
		return nil
	}
	c, cancel := r.cmd(name, args...)
	defer cancel()
	c.Stdin = os.Stdin
	c.Stdout = r.out()
	c.Stderr = r.errw()
	return wrap(name, args, c.Run(), nil)
}

// Output runs a command and returns its stdout with surrounding space
// trimmed. It runs even under DryRun: use it only for commands that read.
// On failure the error includes the command's stderr.
func (r Runner) Output(name string, args ...string) (string, error) {
	out, err := r.Raw(name, args...)
	return strings.TrimSpace(out), err
}

// Raw is Output without trimming, for formats where leading space matters
// (such as `chezmoi status`).
func (r Runner) Raw(name string, args ...string) (string, error) {
	c, cancel := r.cmd(name, args...)
	defer cancel()
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	err := c.Run()
	return stdout.String(), wrap(name, args, err, stderr.Bytes())
}

// Quiet runs a command, discarding its output, and reports whether it
// succeeded. It runs even under DryRun.
func (r Runner) Quiet(name string, args ...string) bool {
	c, cancel := r.cmd(name, args...)
	defer cancel()
	return c.Run() == nil
}

// Try runs a command, discarding its output, and returns nil when it
// succeeded, ErrTimeout when it ran out of time, or its error. It runs even
// under DryRun.
func (r Runner) Try(name string, args ...string) error {
	start := time.Now()
	c, cancel := r.cmd(name, args...)
	defer cancel()
	err := c.Run()
	if err != nil && r.Timeout > 0 && time.Since(start) >= r.Timeout {
		return ErrTimeout
	}
	return err
}

// Output runs a read-only command with the default Runner.
func Output(name string, args ...string) (string, error) {
	return Runner{}.Output(name, args...)
}

// Error is a failed command.
type Error struct {
	Cmd    string
	Err    error
	Stderr string
}

func (e *Error) Error() string {
	msg := fmt.Sprintf("%s: %v", e.Cmd, e.Err)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

func (e *Error) Unwrap() error { return e.Err }

func wrap(name string, args []string, err error, stderr []byte) error {
	if err == nil {
		return nil
	}
	return &Error{Cmd: Format(name, args...), Err: err, Stderr: strings.TrimSpace(string(stderr))}
}

// ExitCode returns the exit code of a failed command, or -1.
func ExitCode(err error) int {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// Look finds a program: $DOT_CHEZMOI or $DOT_MISE for those two if set, else
// PATH, else ~/.local/bin, where dots installs tools it downloads. gs is
// GitStack's gs only (see GitStack), never Ghostscript.
func Look(name string) (string, bool) {
	if strings.ContainsRune(name, filepath.Separator) {
		_, err := os.Stat(name)
		return name, err == nil
	}
	if name == "gs" {
		return GitStack()
	}
	if name == "chezmoi" || name == "mise" {
		if p := os.Getenv("DOT_" + strings.ToUpper(name)); p != "" {
			if _, err := os.Stat(p); err == nil {
				return p, true
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, true
	}
	p := filepath.Join(config.Home(), ".local", "bin", name)
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
		return p, true
	}
	return "", false
}

// Has reports whether a program can be found.
func Has(name string) bool {
	_, ok := Look(name)
	return ok
}

// Format renders a command line for messages, quoting arguments that need it.
func Format(name string, args ...string) string {
	parts := []string{quote(name)}
	for _, a := range args {
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

func quote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,@+%~", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// StdinIsTerminal reports whether stdin is a terminal. Every question dots
// asks reads its answer from stdin, so this, never stdout, decides whether
// dots may ask: under `dots init | tee log` stdout is a pipe and stdin is
// still the terminal. Tests replace it.
var StdinIsTerminal = func() bool { return IsTerminal(os.Stdin) }

// Where Confirm reads answers and writes questions; tests replace them.
var (
	confirmIn  io.Reader = os.Stdin
	confirmOut io.Writer = os.Stderr
)

// Confirm asks a yes/no question on the terminal. def is the answer for an
// empty line. Without a terminal on stdin, or when no answer can be read,
// nobody said yes: it says it couldn't ask and returns false, whatever def
// is. Callers handle --yes themselves, before asking.
func Confirm(question string, def bool) bool {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	if !StdinIsTerminal() {
		fmt.Fprintf(confirmOut, "%s %s no terminal to ask; skipping\n", question, hint)
		return false
	}
	fmt.Fprintf(confirmOut, "%s %s ", question, hint)
	line, err := bufio.NewReader(confirmIn).ReadString('\n')
	if err != nil && line == "" {
		fmt.Fprintln(confirmOut, "\nno answer; skipping")
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return def
	case "y", "yes":
		return true
	default:
		return false
	}
}

// IsTerminal reports whether f is a terminal. It asks the terminal driver,
// so other character devices, such as /dev/null, don't count.
func IsTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}
