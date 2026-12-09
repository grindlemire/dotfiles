// Package sec implements `dots sec`: reading dev secrets from 1Password
// through named profiles. See ../../CONTRACT.md (Secrets).
//
// Values only travel through pipes and child environments: never argv, logs
// or error messages. Errors name refs, never values.
package sec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

const usage = `usage: dots sec <command>

  run <profile> -- cmd [args...]   run cmd with the profile's secrets in its environment
  env <profile>                    print export lines, for eval "$(dots sec env <profile>)"
  ssh-add [<profile>]              load the profile's [ssh] keys into $SSH_AUTH_SOCK (default profile: ssh)
  read [--reveal] [-n] <ref>       print one value (refuses a terminal without --reveal)
  status                           where secrets come from right now, without unlocking

Profiles are <private_dir>/profiles/<name>.toml. Unlock order: local op
(signed in or the 1Password app with Touch ID), the relay on the laptop
([relay] addr in <private_dir>/dot.toml), then op signin with the password.
`

// app holds everything Main touches, so tests can replace it.
type app struct {
	stdin            *os.File
	stdout, stderr   io.Writer
	stdinIsTerminal  bool
	stdoutIsTerminal bool
	goos             string
	home             string
	privateDir       func() (string, error)
	runtimeDir       func() (string, error)
	opBin            string
	appIntegration   func() bool
}

func defaultApp() *app {
	return &app{
		stdin:            os.Stdin,
		stdout:           os.Stdout,
		stderr:           os.Stderr,
		stdinIsTerminal:  IsTerminal(os.Stdin),
		stdoutIsTerminal: IsTerminal(os.Stdout),
		goos:             runtime.GOOS,
		home:             config.Home(),
		privateDir: func() (string, error) {
			cfg, _, err := config.Load()
			return cfg.PrivateDir, err
		},
		runtimeDir:     config.RuntimeDir,
		opBin:          "op",
		appIntegration: AppIntegrationOn,
	}
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	return defaultApp().main(args)
}

// Options replaces parts of the process environment for Run (used by tests).
// Zero fields keep the defaults, except the two terminal flags, which are
// taken as given.
type Options struct {
	Stdin            *os.File
	Stdout, Stderr   io.Writer
	StdinIsTerminal  bool
	StdoutIsTerminal bool
	GOOS             string
	Home             string
	PrivateDir       string
	RuntimeDir       string
	OpBin            string
	AppIntegration   func() bool
}

// Run is Main with parts of the environment replaced.
func Run(args []string, o Options) int {
	a := defaultApp()
	a.stdinIsTerminal = o.StdinIsTerminal
	a.stdoutIsTerminal = o.StdoutIsTerminal
	if o.Stdin != nil {
		a.stdin = o.Stdin
	}
	if o.Stdout != nil {
		a.stdout = o.Stdout
	}
	if o.Stderr != nil {
		a.stderr = o.Stderr
	}
	if o.GOOS != "" {
		a.goos = o.GOOS
	}
	if o.Home != "" {
		a.home = o.Home
	}
	if o.PrivateDir != "" {
		pd := o.PrivateDir
		a.privateDir = func() (string, error) { return pd, nil }
	}
	if o.RuntimeDir != "" {
		rd := o.RuntimeDir
		a.runtimeDir = func() (string, error) { return rd, nil }
	}
	if o.OpBin != "" {
		a.opBin = o.OpBin
	}
	if o.AppIntegration != nil {
		a.appIntegration = o.AppIntegration
	}
	return a.main(args)
}

func (a *app) errorf(format string, args ...any) int {
	fmt.Fprintf(a.stderr, "dots sec: "+format+"\n", args...)
	return 1
}

func (a *app) usageErr(msg string) int {
	if msg != "" {
		fmt.Fprintf(a.stderr, "dots sec: %s\n\n", msg)
	}
	fmt.Fprint(a.stderr, usage)
	return 2
}

func (a *app) main(args []string) int {
	if len(args) == 0 {
		return a.usageErr("")
	}
	switch args[0] {
	case "-h", "--help", "help":
		fmt.Fprint(a.stdout, usage)
		return 0
	case "run":
		return a.cmdRun(args[1:])
	case "env":
		return a.cmdEnv(args[1:])
	case "ssh-add":
		return a.cmdSSHAdd(args[1:])
	case "read":
		return a.cmdRead(args[1:])
	case "status":
		return a.cmdStatus(args[1:])
	default:
		return a.usageErr(fmt.Sprintf("unknown command %q", args[0]))
	}
}

func (a *app) resolver() (*Resolver, error) {
	pd, err := a.privateDir()
	if err != nil {
		return nil, err
	}
	dt, err := LoadDotToml(pd)
	if err != nil {
		return nil, err
	}
	rd, err := a.runtimeDir()
	if err != nil {
		return nil, fmt.Errorf("runtime dir: %w", err)
	}
	r := &Resolver{
		Op:              &Op{Bin: a.opBin},
		RelayAddr:       dt.RelayAddr(),
		RuntimeDir:      rd,
		Stdin:           a.stdin,
		StdinIsTerminal: a.stdinIsTerminal,
		Stderr:          a.stderr,
		AppIntegration:  a.appIntegration,
	}
	return r, nil
}

func (a *app) loadProfile(name string) (*Profile, error) {
	pd, err := a.privateDir()
	if err != nil {
		return nil, err
	}
	return LoadProfile(pd, name)
}

// readProfileEnv resolves every [env] ref of the profile in one round.
func (a *app) readProfileEnv(ctx context.Context, p *Profile) (map[string]string, error) {
	if len(p.Env) == 0 {
		return map[string]string{}, nil
	}
	refs := make([]string, 0, len(p.Env))
	for _, n := range p.EnvNames() {
		refs = append(refs, p.Env[n])
	}
	r, err := a.resolver()
	if err != nil {
		return nil, err
	}
	vals, _, err := r.Read(ctx, refs)
	if err != nil {
		return nil, err
	}
	env := make(map[string]string, len(p.Env))
	for n, ref := range p.Env {
		env[n] = vals[ref]
	}
	return env, nil
}

func (a *app) cmdRun(args []string) int {
	if len(args) < 2 {
		return a.usageErr("run needs a profile and a command: dots sec run <profile> -- cmd [args...]")
	}
	name, rest := args[0], args[1:]
	if rest[0] == "--" {
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return a.usageErr("run needs a command after --")
	}
	p, err := a.loadProfile(name)
	if err != nil {
		return a.errorf("%v", err)
	}
	ctx := context.Background()
	env, err := a.readProfileEnv(ctx, p)
	if err != nil {
		return a.errorf("%v", err)
	}

	cmd := exec.Command(rest[0], rest[1:]...)
	cmd.Env = mergeEnv(os.Environ(), env)
	cmd.Stdin = a.stdin
	cmd.Stdout = a.stdout
	cmd.Stderr = a.stderr
	return runForwardingSignals(cmd, a.stderr)
}

// mergeEnv returns base with the names in add replaced or appended.
func mergeEnv(base []string, add map[string]string) []string {
	out := make([]string, 0, len(base)+len(add))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := add[k]; !ok {
			out = append(out, kv)
		}
	}
	for k, v := range add {
		out = append(out, k+"="+v)
	}
	return out
}

// runForwardingSignals runs cmd and returns its exit code (128+signal when
// killed). Terminal signals reach the child through its process group, so
// dots only swallows them; SIGTERM and SIGHUP sent to dots are passed on.
func runForwardingSignals(cmd *exec.Cmd, stderr io.Writer) int {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigs)
	if err := cmd.Start(); err != nil {
		fmt.Fprintf(stderr, "dots sec: %s: %v\n", cmd.Args[0], errors.Unwrap(err))
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return 127
		}
		return 126
	}
	done := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-sigs:
				if s == syscall.SIGTERM || s == syscall.SIGHUP {
					cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	err := cmd.Wait()
	close(done)
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	fmt.Fprintf(stderr, "dots sec: %s: %v\n", cmd.Args[0], err)
	return 1
}

func (a *app) cmdEnv(args []string) int {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return a.usageErr("env takes one profile: eval \"$(dots sec env <profile>)\"")
	}
	if a.stdoutIsTerminal {
		return a.errorf("refusing to print secrets to a terminal; use eval \"$(dots sec env %s)\" or dots sec run %s -- cmd", args[0], args[0])
	}
	p, err := a.loadProfile(args[0])
	if err != nil {
		return a.errorf("%v", err)
	}
	env, err := a.readProfileEnv(context.Background(), p)
	if err != nil {
		return a.errorf("%v", err)
	}
	var b strings.Builder
	for _, n := range p.EnvNames() {
		fmt.Fprintf(&b, "export %s=%s\n", n, ShellQuote(env[n]))
	}
	if _, err := io.WriteString(a.stdout, b.String()); err != nil {
		return a.errorf("writing output: %v", err)
	}
	return 0
}

// ShellQuote quotes s for POSIX shells with single quotes.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (a *app) cmdRead(args []string) int {
	var reveal, noNewline bool
	var pos []string
	for _, arg := range args {
		switch arg {
		case "--reveal":
			reveal = true
		case "-n", "--no-newline":
			noNewline = true
		default:
			if strings.HasPrefix(arg, "-") {
				return a.usageErr(fmt.Sprintf("unknown flag %s", arg))
			}
			pos = append(pos, arg)
		}
	}
	if len(pos) != 1 {
		return a.usageErr("read takes one ref: dots sec read [--reveal] [-n] op://vault/item/field")
	}
	ref := ExpandMachine(pos[0], Machine())
	if err := ValidateRef(ref); err != nil {
		return a.errorf("%v", err)
	}
	if a.stdoutIsTerminal && !reveal {
		return a.errorf("refusing to print a secret to a terminal; pipe it, or pass --reveal")
	}
	r, err := a.resolver()
	if err != nil {
		return a.errorf("%v", err)
	}
	vals, _, err := r.Read(context.Background(), []string{ref})
	if err != nil {
		return a.errorf("%v", err)
	}
	v := vals[ref]
	if !noNewline {
		v += "\n"
	}
	if _, err := io.WriteString(a.stdout, v); err != nil {
		return a.errorf("writing output: %v", err)
	}
	return 0
}

// OnePasswordAgentSocket is where the 1Password app's SSH agent listens on
// macOS.
func OnePasswordAgentSocket(home string) string {
	return filepath.Join(home, "Library", "Group Containers", "2BUA8C4S2C.com.1password", "t", "agent.sock")
}

func (a *app) cmdSSHAdd(args []string) int {
	if len(args) > 1 || (len(args) == 1 && strings.HasPrefix(args[0], "-")) {
		return a.usageErr("ssh-add takes at most one profile")
	}
	name := "ssh"
	if len(args) == 1 {
		name = args[0]
	}
	if a.goos == "darwin" {
		if _, err := os.Stat(OnePasswordAgentSocket(a.home)); err == nil {
			fmt.Fprintln(a.stdout, "dots sec: the 1Password SSH agent serves your keys on this Mac (Touch ID per use); ssh-add isn't needed")
			return 0
		}
	}
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return a.errorf("SSH_AUTH_SOCK is not set; start the session agent first")
	}
	if _, err := os.Stat(sock); err != nil {
		return a.errorf("no ssh agent answers at $SSH_AUTH_SOCK; start the session agent first")
	}
	p, err := a.loadProfile(name)
	if err != nil {
		return a.errorf("%v", err)
	}
	if len(p.SSH) == 0 {
		return a.errorf("profile %q has no [ssh] keys", name)
	}
	r, err := a.resolver()
	if err != nil {
		return a.errorf("%v", err)
	}
	vals, _, err := r.Read(context.Background(), p.SSH)
	if err != nil {
		return a.errorf("%v", err)
	}
	failed := 0
	for _, ref := range p.SSH {
		key := vals[ref]
		if !strings.HasSuffix(key, "\n") {
			key += "\n" // ssh-add rejects a key without a final newline
		}
		cmd := exec.Command("ssh-add", "-")
		cmd.Stdin = strings.NewReader(key)
		cmd.Stdout = a.stdout
		cmd.Stderr = a.stderr
		if err := cmd.Run(); err != nil {
			fmt.Fprintf(a.stderr, "dots sec: couldn't load %s into the ssh agent\n", ref)
			failed++
		}
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func (a *app) cmdStatus(args []string) int {
	if len(args) != 0 {
		return a.usageErr("status takes no arguments")
	}
	r, err := a.resolver()
	if err != nil {
		return a.errorf("%v", err)
	}
	u := r.Status(context.Background())
	printStatus(a.stdout, u, a.goos)
	if u.Next() == "" {
		return 1
	}
	return 0
}

// printStatus writes where the next read's secrets would come from, then
// each unlock method: 1Password on this machine, the relay, the password.
func printStatus(w io.Writer, u Unlocks, goos string) {
	local := u.OpInstalled && (u.SignedIn || u.Session || u.App)
	switch u.Next() {
	case MethodLocal:
		if u.SignedIn {
			fmt.Fprintf(w, "  Secrets come from: 1Password on this machine (signed in)\n\n")
		} else {
			fmt.Fprintf(w, "  Secrets come from: 1Password on this machine (Touch ID on first use)\n\n")
		}
	case MethodSession:
		fmt.Fprintf(w, "  Secrets come from: 1Password on this machine (signed in earlier)\n\n")
	case MethodRelay:
		fmt.Fprintf(w, "  Secrets come from: your laptop, through the relay (approve each read there)\n\n")
	case MethodSignin:
		fmt.Fprintf(w, "  Secrets come from: 1Password, once you type its password here\n\n")
	default:
		fmt.Fprintf(w, "  Secrets come from: nowhere right now\n\n")
	}

	p := ui.New(w)
	p.Group("1Password")
	switch {
	case !u.OpInstalled:
		p.Fail("the 1Password CLI isn't installed")
		p.Fix("dots apply")
	case u.SignedIn:
		p.OK("CLI signed in")
	case u.Session:
		p.OK("CLI signed in earlier, and that sign-in still works")
	case u.App:
		p.OK("CLI integration on")
	case goos == "darwin":
		p.Warn("CLI integration is off")
		p.Detail("turn it on: 1Password > Settings > Developer > Integrate with 1Password CLI")
	default:
		p.Info("not signed in on this machine")
	}

	p.Group("Relay")
	switch {
	case u.RelayAddr == "":
		p.Info("not set up")
	case u.RelayErr == nil:
		p.OK("your laptop answers")
	case local && goos == "darwin":
		p.Info("not running (only your other machines need it)")
		p.Detail("start it: dots relay install")
	case !errors.Is(u.RelayErr, ErrRelayUnreachable):
		p.Warn("your laptop's relay answered with an error")
		p.Detail("on the laptop: dots relay status")
	case local:
		p.Info("your laptop's relay doesn't answer (not needed here)")
	default:
		p.Warn("your laptop's relay doesn't answer")
		p.Detail("on the laptop: dots relay install")
	}

	if !local && u.OpInstalled {
		p.Group("Password")
		switch {
		case !u.Terminal:
			p.Info("needs a terminal to ask for it")
		case u.AccountsErr != nil:
			p.Fail("couldn't list the 1Password accounts on this machine")
			p.Detail("%v", u.AccountsErr)
		case u.Accounts == 0:
			p.Warn("no 1Password account added on this machine")
			p.Fix("op account add")
		default:
			p.OK("asks for your 1Password password here")
		}
	}
	p.Summary("")
}

// IsTerminal reports whether f is a terminal.
func IsTerminal(f *os.File) bool { return run.IsTerminal(f) }
