// Package relay implements `dots relay`: the laptop serves secrets to the
// same user's other devices over the tailnet, read with the local op (Touch
// ID). See ../../CONTRACT.md (Relay).
package relay

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/sec"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

const usage = `usage: dots relay [command]

  (none)                       serve in the foreground on this machine's tailnet IPv4
  install [--force] [--dry-run]    macOS: start the relay at login (launchd agent)
  uninstall [--force] [--dry-run]  macOS: stop it and remove the launchd agent
  status                       is it running, where, and its last requests

The port comes from [relay] addr in <private_dir>/dot.toml (default 7419).
Only callers Tailscale identifies as this machine's own user, on untagged
devices, are answered.
`

// Label is the launchd label of the relay agent.
const Label = "com.github.grindlemire.dots-relay"

// app holds everything Main touches, so tests can replace it.
type app struct {
	stdout, stderr io.Writer
	goos           string
	home           string
	uid            int
	exe            func() (string, error)
	privateDir     func() (string, error)
	launchctl      func(args ...string) ([]byte, error)
	tailnetIP      func(ctx context.Context) (string, error)
	self           func(ctx context.Context) (Self, error)
}

func defaultApp() *app {
	return &app{
		stdout: os.Stdout,
		stderr: os.Stderr,
		goos:   runtime.GOOS,
		home:   config.Home(),
		uid:    os.Getuid(),
		exe:    os.Executable,
		privateDir: func() (string, error) {
			cfg, _, err := config.Load()
			return cfg.PrivateDir, err
		},
		launchctl: func(args ...string) ([]byte, error) {
			return exec.Command("launchctl", args...).CombinedOutput()
		},
		tailnetIP: tailnetIPv4,
		self:      tailscaleSelf,
	}
}

// Main runs the command with the arguments after its name and returns the
// process exit code.
func Main(args []string) int {
	return defaultApp().main(args)
}

func (a *app) errorf(format string, args ...any) int {
	fmt.Fprintf(a.stderr, "dots relay: "+format+"\n", args...)
	return 1
}

// done prints the one line an install or uninstall ends with.
func (a *app) done(format string, args ...any) {
	p := ui.New(a.stdout)
	p.Group("Relay")
	p.OK(format, args...)
}

func (a *app) usageErr(msg string) int {
	if msg != "" {
		fmt.Fprintf(a.stderr, "dots relay: %s\n\n", msg)
	}
	fmt.Fprint(a.stderr, usage)
	return 2
}

func (a *app) main(args []string) int {
	if len(args) == 0 {
		return a.serve()
	}
	cmd, rest := args[0], args[1:]
	var force, dry bool
	for _, f := range rest {
		switch f {
		case "--force":
			force = true
		case "--dry-run", "-n":
			dry = true
		default:
			return a.usageErr(fmt.Sprintf("unknown argument %q", f))
		}
	}
	switch cmd {
	case "-h", "--help", "help":
		fmt.Fprint(a.stdout, usage)
		return 0
	case "install":
		return a.install(force, dry)
	case "uninstall":
		return a.uninstall(force, dry)
	case "status":
		if force || dry {
			return a.usageErr("status takes no flags")
		}
		return a.status()
	default:
		return a.usageErr(fmt.Sprintf("unknown command %q", cmd))
	}
}

func (a *app) port() (string, error) {
	pd, err := a.privateDir()
	if err != nil {
		return "", err
	}
	dt, err := sec.LoadDotToml(pd)
	if err != nil {
		return "", err
	}
	return dt.RelayPort(), nil
}

// listenAddr is <tailnet IPv4>:<port>; it fails when Tailscale isn't up.
func (a *app) listenAddr(ctx context.Context) (string, Self, error) {
	self, err := a.self(ctx)
	if err != nil {
		return "", Self{}, err
	}
	ip, err := a.tailnetIP(ctx)
	if err != nil {
		return "", Self{}, err
	}
	port, err := a.port()
	if err != nil {
		return "", Self{}, err
	}
	return net.JoinHostPort(ip, port), self, nil
}

func (a *app) serve() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	addr, self, err := a.listenAddr(ctx)
	if err != nil {
		return a.errorf("not starting: %v", err)
	}
	if len(self.Tags) > 0 {
		return a.errorf("not starting: this machine is a tagged Tailscale node (%s); the relay runs on your own laptop", strings.Join(self.Tags, ","))
	}
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return a.errorf("%v", err)
	}
	op := &sec.Op{Bin: "op"}
	if !op.Available() {
		fmt.Fprintln(a.stderr, "dots relay: the 1Password CLI isn't installed, so reads fail until it is\n  fix: dots apply")
	}
	s := &Server{
		SelfLogin: self.Login,
		Whois:     tailscaleWhois,
		Read:      op.Inject,
		Log:       log.New(a.stderr, "", log.LstdFlags),
	}
	s.logf("listening on %s for %s", addr, self.Login)
	if err := serveUntil(ctx, ln, s.Handler()); err != nil {
		return a.errorf("%v", err)
	}
	return 0
}

// serveUntil serves h on ln until ctx is done.
func serveUntil(ctx context.Context, ln net.Listener, h http.Handler) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      4 * time.Minute, // a read may wait for Touch ID
		IdleTimeout:       time.Minute,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(sctx)
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}

// Paths of the launchd agent and its log.
func (a *app) plistPath() string {
	return filepath.Join(a.home, "Library", "LaunchAgents", Label+".plist")
}

func (a *app) logPath() string {
	return filepath.Join(a.home, "Library", "Logs", "dots-relay.log")
}

func (a *app) domain() string { return fmt.Sprintf("gui/%d", a.uid) }

func (a *app) loaded() bool {
	_, err := a.launchctl("print", a.domain()+"/"+Label)
	return err == nil
}

func (a *app) install(force, dry bool) int {
	if a.goos != "darwin" {
		return a.errorf("install is macOS only (the relay runs on the laptop)")
	}
	exe, err := a.exe()
	if err != nil {
		return a.errorf("finding the dots binary's path: %v", err)
	}
	want := plist(exe, a.logPath(), launchdPath(exe), os.Getenv("DOTS_CONFIG"))
	path := a.plistPath()
	bootstrap := []string{"bootstrap", a.domain(), path}
	bootout := []string{"bootout", a.domain() + "/" + Label}

	have, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return a.errorf("%v", err)
	}
	same := exists && bytes.Equal(have, []byte(want))
	if exists && !same && !force {
		return a.errorf("%s is already there and differs from what dots would write\n  to replace it: dots relay install --force", config.Collapse(path))
	}

	if dry {
		if same {
			fmt.Fprintf(a.stdout, "%s is already up to date\n", path)
		} else {
			fmt.Fprintf(a.stdout, "would write %s:\n%s\n", path, want)
		}
		if exists && !same {
			fmt.Fprintf(a.stdout, "launchctl %s\n", strings.Join(bootout, " "))
		}
		fmt.Fprintf(a.stdout, "mkdir -p %s\n", filepath.Dir(a.logPath()))
		fmt.Fprintf(a.stdout, "launchctl %s\n", strings.Join(bootstrap, " "))
		return 0
	}

	if same && a.loaded() {
		a.done("already starts at login")
		return 0
	}
	if exists && !same {
		a.launchctl(bootout...) // may not be loaded; that's fine
	}
	if !same {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return a.errorf("%v", err)
		}
		if err := writeFile(path, []byte(want), exists); err != nil {
			return a.errorf("%v", err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(a.logPath()), 0o755); err != nil {
		return a.errorf("%v", err)
	}
	if out, err := a.launchctl(bootstrap...); err != nil {
		return a.errorf("couldn't start the relay: %s", strings.TrimSpace(string(out)))
	}
	a.done("running, and starts at login (log: %s)", config.Collapse(a.logPath()))
	return 0
}

// writeFile creates path (failing if it appeared meanwhile) unless replace
// is set, in which case it overwrites.
func writeFile(path string, data []byte, replace bool) error {
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if replace {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (a *app) uninstall(force, dry bool) int {
	if a.goos != "darwin" {
		return a.errorf("uninstall is macOS only")
	}
	path := a.plistPath()
	have, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		a.done("wasn't set to start at login; nothing to do")
		return 0
	}
	if err != nil {
		return a.errorf("%v", err)
	}
	if !bytes.Contains(have, []byte("<string>"+Label+"</string>")) && !force {
		return a.errorf("%s doesn't look like the dots relay's\n  to remove it anyway: dots relay uninstall --force", config.Collapse(path))
	}
	bootout := []string{"bootout", a.domain() + "/" + Label}
	if dry {
		fmt.Fprintf(a.stdout, "launchctl %s\nrm %s\n", strings.Join(bootout, " "), path)
		return 0
	}
	if a.loaded() {
		if out, err := a.launchctl(bootout...); err != nil {
			return a.errorf("couldn't stop the relay: %s", strings.TrimSpace(string(out)))
		}
	}
	if err := os.Remove(path); err != nil {
		return a.errorf("%v", err)
	}
	a.done("stopped, and won't start at login")
	return 0
}

func (a *app) status() int {
	ctx := context.Background()
	code := 0
	fixed := false // the install fix is already printed
	p := ui.New(a.stdout)
	p.Group("Relay")
	addr, self, err := a.listenAddr(ctx)
	if err != nil {
		p.Fail("can't tell where it would listen")
		p.Detail("%v", err)
		code = 1
	} else if err := sec.NewRelayClient(addr).Health(ctx); err != nil {
		// Only other machines need it, and only once secrets are in 1Password.
		p.Info("not running (only your other machines need it)")
		p.Detail("start it: dots relay install")
		fixed = true
	} else {
		p.OK("running at %s, for %s", addr, self.Login)
	}
	if a.goos == "darwin" {
		p.Group("At login")
		switch _, err := os.Stat(a.plistPath()); {
		case err != nil:
			p.Info("doesn't start at login")
			if !fixed {
				p.Detail("to start it: dots relay install")
			}
		case a.loaded():
			p.OK("starts at login")
		default:
			p.Warn("set to start at login, but not loaded")
			if !fixed {
				p.Fix("dots relay install")
			}
		}
	}
	if lines := lastLines(a.logPath(), 10); len(lines) > 0 {
		p.Group("Recent")
		p.Info("last requests (%s):", config.Collapse(a.logPath()))
		for _, l := range lines {
			p.Detail("%s", l)
		}
	}
	p.Summary("")
	return code
}

// lastLines returns up to n last lines of the file at path.
func lastLines(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > 256<<10 {
		f.Seek(-256<<10, io.SeekEnd)
	}
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
		if len(lines) > n {
			lines = lines[1:]
		}
	}
	return lines
}

// launchdPath is the PATH the agent runs with: dots' own folder, op's
// folder, Homebrew and the system folders.
func launchdPath(exe string) string {
	dirs := []string{filepath.Dir(exe)}
	if p, err := exec.LookPath("op"); err == nil {
		dirs = append(dirs, filepath.Dir(p))
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin")
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return strings.Join(out, ":")
}

func xmlEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// plist is the launchd agent that runs `<exe> relay` at login and keeps it
// running.
func plist(exe, logPath, path, dotConfig string) string {
	env := "\t\t<key>PATH</key>\n\t\t<string>" + xmlEscape(path) + "</string>\n"
	if dotConfig != "" {
		env += "\t\t<key>DOTS_CONFIG</key>\n\t\t<string>" + xmlEscape(dotConfig) + "</string>\n"
	}
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + Label + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(exe) + `</string>
		<string>relay</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
` + env + `	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>30</integer>
	<key>StandardOutPath</key>
	<string>` + xmlEscape(logPath) + `</string>
	<key>StandardErrorPath</key>
	<string>` + xmlEscape(logPath) + `</string>
</dict>
</plist>
`
}
