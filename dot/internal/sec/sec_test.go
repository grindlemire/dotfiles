package sec

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/sec/sectest"
)

// env is one test's fake world: a private repo, a runtime dir, a fake op.
type env struct {
	t       *testing.T
	dir     string
	private string
	runtime string
	op      *sectest.Op
	stdout  bytes.Buffer
	stderr  bytes.Buffer
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	e := &env{t: t, dir: dir, private: filepath.Join(dir, "private"), runtime: filepath.Join(dir, "run")}
	for _, d := range []string{filepath.Join(e.private, "profiles"), e.runtime} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	e.op = sectest.NewOp(t, dir)
	t.Setenv("DOT_MACHINE", "Box1")
	t.Setenv("OP_ACCOUNT", "")
	e.profile("app", `
[env]
API_KEY = "op://dev-global/acme/API_KEY"
OTHER = "op://dev-global/acme/OTHER"
`)
	t.Cleanup(func() { e.assertNoValues() })
	return e
}

func (e *env) profile(name, body string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.private, "profiles", name+".toml"), []byte(body), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) relayAddr(addr string) {
	e.t.Helper()
	body := "[relay]\naddr = \"" + addr + "\"\n"
	if err := os.WriteFile(filepath.Join(e.private, "dot.toml"), []byte(body), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) opts(stdoutTTY, stdinTTY bool) Options {
	return Options{
		Stdout:           &e.stdout,
		Stderr:           &e.stderr,
		StdoutIsTerminal: stdoutTTY,
		StdinIsTerminal:  stdinTTY,
		PrivateDir:       e.private,
		RuntimeDir:       e.runtime,
		OpBin:            e.op.Bin,
		AppIntegration:   func() bool { return e.op.Has("app_ok") },
		GOOS:             "linux",
		Home:             filepath.Join(e.dir, "home"),
	}
}

func (e *env) run(args ...string) int {
	return Run(args, e.opts(false, false))
}

func (e *env) resolver(stdinTTY bool) *Resolver {
	dt, err := LoadDotToml(e.private)
	if err != nil {
		e.t.Fatal(err)
	}
	return &Resolver{
		Op:              &Op{Bin: e.op.Bin},
		RelayAddr:       dt.RelayAddr(),
		RuntimeDir:      e.runtime,
		Stdin:           strings.NewReader(""),
		StdinIsTerminal: stdinTTY,
		Stderr:          &e.stderr,
		AppIntegration:  func() bool { return e.op.Has("app_ok") },
	}
}

// assertNoValues checks that no secret value reached stderr or op's argv.
func (e *env) assertNoValues() {
	e.t.Helper()
	if strings.Contains(e.stderr.String(), sectest.ValueMarker) {
		e.t.Errorf("a secret value reached stderr:\n%s", e.stderr.String())
	}
	for _, c := range e.op.Calls(e.t) {
		if strings.Contains(c, sectest.ValueMarker) {
			e.t.Errorf("a secret value reached op's argv: %q", c)
		}
	}
}

// fakeRelay serves POST /read with the fake op's naming scheme and counts hits.
func fakeRelay(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Write([]byte("ok\n"))
			return
		}
		hits.Add(1)
		if status != http.StatusOK {
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(ReadResponse{Error: "nope"})
			return
		}
		var req ReadRequest
		json.NewDecoder(r.Body).Decode(&req)
		vals := map[string]string{}
		for _, ref := range req.Refs {
			vals[ref] = "S3CRET-relay-" + ref[strings.LastIndex(ref, "/")+1:]
		}
		json.NewEncoder(w).Encode(ReadResponse{Values: vals})
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func closedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	return addr
}

func countPrefix(lines []string, prefix string) int {
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

func TestLoadProfile(t *testing.T) {
	e := newEnv(t)
	e.profile("m", `
[env]
TOKEN = "op://dev-{{machine}}/gh/token"
[ssh]
keys = ["op://dev-{{ machine }}/ssh/private key"]
`)
	p, err := LoadProfile(e.private, "m")
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Env["TOKEN"]; got != "op://dev-box1/gh/token" {
		t.Errorf("TOKEN ref = %q", got)
	}
	if len(p.SSH) != 1 || p.SSH[0] != "op://dev-box1/ssh/private key" {
		t.Errorf("ssh keys = %q", p.SSH)
	}

	bad := map[string]string{
		"noop":    "[env]\nX = \"https://example.com\"\n",
		"brace":   "[env]\nX = \"op://a/b/c}}{{\"\n",
		"short":   "[env]\nX = \"op://a/b\"\n",
		"envname": "[env]\n\"1X\" = \"op://a/b/c\"\n",
		"unknown": "[env]\nX = \"op://a/b/c\"\n[other]\ny = 1\n",
	}
	for name, body := range bad {
		e.profile(name, body)
		if _, err := LoadProfile(e.private, name); err == nil {
			t.Errorf("profile %s: want an error", name)
		}
	}
	if _, err := LoadProfile(e.private, "../etc"); err == nil {
		t.Error("want an error for a path-like profile name")
	}
	if _, err := LoadProfile(e.private, "missing"); err == nil || !strings.Contains(err.Error(), "no profile") {
		t.Errorf("missing profile: err = %v", err)
	}
}

func TestDotTomlRelayAddr(t *testing.T) {
	for in, want := range map[string]string{"": "", "laptop": "laptop:7419", "laptop:1234": "laptop:1234", "10.0.0.1": "10.0.0.1:7419"} {
		var d DotToml
		d.Relay.Addr = in
		if got := d.RelayAddr(); got != want {
			t.Errorf("RelayAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInjectOneCallAllValues(t *testing.T) {
	e := newEnv(t)
	e.op.Set(t, "whoami_ok", "")
	refs := []string{"op://v/i/A", "op://v/i/multiline", "op://v/item with space/quote", "op://v/i/A"}
	vals, err := (&Op{Bin: e.op.Bin}).Inject(context.Background(), refs)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"op://v/i/A":                   "S3CRET-A",
		"op://v/i/multiline":           sectest.MultilineValue,
		"op://v/item with space/quote": sectest.QuoteValue,
	}
	for k, v := range want {
		if vals[k] != v {
			t.Errorf("%s: got %q, want %q", k, vals[k], v)
		}
	}
	if n := countPrefix(e.op.Calls(t), "inject"); n != 1 {
		t.Errorf("op inject called %d times, want 1", n)
	}
}

func TestUnlockLocalWhoami(t *testing.T) {
	e := newEnv(t)
	srv, hits := fakeRelay(t, http.StatusOK)
	e.relayAddr(srv.Listener.Addr().String())
	e.op.Set(t, "whoami_ok", "")
	vals, m, err := e.resolver(true).Read(context.Background(), []string{"op://v/i/A", "op://v/i/B"})
	if err != nil {
		t.Fatal(err)
	}
	if m != MethodLocal || vals["op://v/i/B"] != "S3CRET-B" {
		t.Errorf("method %q vals %d", m, len(vals))
	}
	if hits.Load() != 0 {
		t.Error("relay was asked although local op works")
	}
}

func TestUnlockAppIntegration(t *testing.T) {
	e := newEnv(t)
	e.op.Set(t, "app_ok", "")
	_, m, err := e.resolver(false).Read(context.Background(), []string{"op://v/i/A"})
	if err != nil || m != MethodLocal {
		t.Fatalf("method %q err %v", m, err)
	}
}

func TestUnlockRelay(t *testing.T) {
	e := newEnv(t)
	srv, hits := fakeRelay(t, http.StatusOK)
	e.relayAddr(srv.Listener.Addr().String())
	vals, m, err := e.resolver(true).Read(context.Background(), []string{"op://v/i/A", "op://v/i/B"})
	if err != nil {
		t.Fatal(err)
	}
	if m != MethodRelay || vals["op://v/i/A"] != "S3CRET-relay-A" {
		t.Errorf("method %q", m)
	}
	if hits.Load() != 1 {
		t.Errorf("relay hit %d times, want 1 (all refs in one request)", hits.Load())
	}
	if e.op.Has("signed_in") {
		t.Error("signed in although the relay answered")
	}
}

func TestUnlockRelayForbiddenFallsThrough(t *testing.T) {
	e := newEnv(t)
	srv, _ := fakeRelay(t, http.StatusForbidden)
	e.relayAddr(srv.Listener.Addr().String())
	e.op.Set(t, "token", "tok-1")
	_, m, err := e.resolver(true).Read(context.Background(), []string{"op://v/i/A"})
	if err != nil || m != MethodSignin {
		t.Fatalf("method %q err %v", m, err)
	}
}

func TestUnlockRelayErrorIsFinal(t *testing.T) {
	e := newEnv(t)
	srv, _ := fakeRelay(t, http.StatusBadGateway)
	e.relayAddr(srv.Listener.Addr().String())
	e.op.Set(t, "token", "tok-1")
	_, _, err := e.resolver(true).Read(context.Background(), []string{"op://v/i/A"})
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err = %v, want the relay's 502", err)
	}
	if e.op.Has("signed_in") {
		t.Error("a relay read error must not fall through to a password prompt")
	}
}

func TestUnlockSigninAndSessionReuse(t *testing.T) {
	for name, addr := range map[string]func(t *testing.T) string{
		"refused":   closedAddr,
		"blackhole": func(*testing.T) string { return "192.0.2.1:7419" }, // TEST-NET-1: never answers
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.relayAddr(addr(t))
			e.op.Set(t, "token", "tok-123")
			start := time.Now()
			vals, m, err := e.resolver(true).Read(context.Background(), []string{"op://v/i/A"})
			if err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); d > 3*time.Second {
				t.Errorf("falling through an unreachable relay took %v", d)
			}
			if m != MethodSignin || vals["op://v/i/A"] != "S3CRET-A" {
				t.Errorf("method %q", m)
			}
			fi, err := os.Stat(filepath.Join(e.runtime, "op-session"))
			if err != nil {
				t.Fatal(err)
			}
			if fi.Mode().Perm() != 0o600 {
				t.Errorf("session cache mode %v, want 0600", fi.Mode().Perm())
			}
			if strings.Contains(e.stderr.String(), "tok-123") {
				t.Error("session token printed")
			}

			// Second read: the cached session is reused, no new signin.
			e.op.Clear(t, "signed_in")
			_, m, err = e.resolver(true).Read(context.Background(), []string{"op://v/i/B"})
			if err != nil || m != MethodSession {
				t.Fatalf("second read: method %q err %v", m, err)
			}
			if e.op.Has("signed_in") || countPrefix(e.op.Calls(t), "signin") != 1 {
				t.Error("signed in again although the cached session is valid")
			}
			for _, c := range e.op.Calls(t) {
				if strings.Contains(c, "tok-123") {
					t.Errorf("session token in op argv: %q", c)
				}
			}

			// A rejected cached token is dropped.
			e.op.Set(t, "token", "tok-new")
			if e.resolver(true).cachedSession(context.Background()) != nil {
				t.Error("stale session accepted")
			}
			if _, err := os.Stat(filepath.Join(e.runtime, "op-session")); !os.IsNotExist(err) {
				t.Error("stale session file kept")
			}
		})
	}
}

func TestUnlockNothingWorks(t *testing.T) {
	e := newEnv(t)
	e.relayAddr(closedAddr(t))
	_, _, err := e.resolver(false).Read(context.Background(), []string{"op://v/i/A"})
	if err == nil || !strings.Contains(err.Error(), "no terminal to ask") || !strings.Contains(err.Error(), "relay doesn't answer") {
		t.Fatalf("err = %v", err)
	}

	e.op.Set(t, "no_accounts", "")
	_, _, err = e.resolver(true).Read(context.Background(), []string{"op://v/i/A"})
	if err == nil || !strings.Contains(err.Error(), "op account add") {
		t.Fatalf("err = %v", err)
	}

	r := e.resolver(true)
	r.Op = &Op{Bin: filepath.Join(e.dir, "no-such-op")}
	r.RelayAddr = ""
	_, _, err = r.Read(context.Background(), []string{"op://v/i/A"})
	if err == nil || !strings.Contains(err.Error(), "CLI isn't installed") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunPassesEnvAndExitCode(t *testing.T) {
	e := newEnv(t)
	e.op.Set(t, "whoami_ok", "")
	out := filepath.Join(e.dir, "child-out")
	t.Setenv("API_KEY", "old")
	code := e.run("run", "app", "--", "sh", "-c", `printf '%s|%s' "$API_KEY" "$OTHER" > "$0"; exit 7`, out)
	if code != 7 {
		t.Fatalf("exit %d, want 7; stderr: %s", code, e.stderr.String())
	}
	b, _ := os.ReadFile(out)
	if string(b) != "S3CRET-API_KEY|S3CRET-OTHER" {
		t.Errorf("child saw %q", b)
	}
	if n := countPrefix(e.op.Calls(t), "inject"); n != 1 {
		t.Errorf("inject called %d times, want 1", n)
	}

	if code := e.run("run", "app", "--", filepath.Join(e.dir, "no-such-cmd")); code != 127 {
		t.Errorf("missing command: exit %d, want 127", code)
	}
	if code := e.run("run", "app"); code != 2 {
		t.Errorf("no command: exit %d, want 2", code)
	}
}

func TestRunErrorsNameRefsNotValues(t *testing.T) {
	e := newEnv(t)
	e.op.Set(t, "whoami_ok", "")
	e.op.Set(t, "fail_inject", "")
	if code := e.run("run", "app", "--", "true"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(e.stderr.String(), "op://dev-global/acme/API_KEY") {
		t.Errorf("error should name the refs: %s", e.stderr.String())
	}
}

func TestEnvRefusesTerminalAndQuotes(t *testing.T) {
	e := newEnv(t)
	e.op.Set(t, "whoami_ok", "")
	e.profile("q", "[env]\nQ = \"op://v/i/quote\"\nM = \"op://v/i/multiline\"\n")

	if code := Run([]string{"env", "q"}, e.opts(true, true)); code != 1 {
		t.Fatalf("terminal: exit %d, want 1", code)
	}
	if e.stdout.Len() != 0 || len(e.op.Calls(t)) != 0 {
		t.Fatal("env read or printed secrets for a terminal")
	}

	if code := e.run("env", "q"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	if !strings.HasPrefix(e.stdout.String(), "export M='") {
		t.Errorf("output not sorted export lines: %q", e.stdout.String())
	}
	// eval the output in a real shell and compare.
	script := e.stdout.String() + `printf '%s' "$Q" > "$1"; printf '%s' "$M" > "$2"`
	q, m := filepath.Join(e.dir, "q"), filepath.Join(e.dir, "m")
	if out, err := exec.Command("sh", "-c", script, "sh", q, m).CombinedOutput(); err != nil {
		t.Fatalf("eval: %v: %s", err, out)
	}
	if b, _ := os.ReadFile(q); string(b) != sectest.QuoteValue {
		t.Errorf("Q after eval = %q", b)
	}
	if b, _ := os.ReadFile(m); string(b) != sectest.MultilineValue {
		t.Errorf("M after eval = %q", b)
	}
}

func TestRead(t *testing.T) {
	e := newEnv(t)
	e.op.Set(t, "whoami_ok", "")
	if code := Run([]string{"read", "op://v/i/A"}, e.opts(true, true)); code != 1 || e.stdout.Len() != 0 {
		t.Fatalf("terminal without --reveal: exit %d, out %q", code, e.stdout.String())
	}
	if code := Run([]string{"read", "--reveal", "op://v/i/A"}, e.opts(true, true)); code != 0 || e.stdout.String() != "S3CRET-A\n" {
		t.Fatalf("--reveal: exit %d", code)
	}
	e.stdout.Reset()
	if code := e.run("read", "-n", "op://dev-{{machine}}/i/B"); code != 0 || e.stdout.String() != "S3CRET-B" {
		t.Fatalf("pipe: exit %d", code)
	}
	if !strings.Contains(strings.Join(e.op.Calls(t), "\n"), "inject") {
		t.Error("op inject not used")
	}
	if code := e.run("read", "https://example.com"); code != 1 {
		t.Errorf("non-op ref: exit %d", code)
	}
}

func TestSSHAdd(t *testing.T) {
	e := newEnv(t)
	e.op.Set(t, "whoami_ok", "")
	bin := filepath.Join(e.dir, "bin")
	os.MkdirAll(bin, 0o755)
	log := sectest.NewSSHAdd(t, bin)
	sectest.PrependPath(t, bin)
	sock := filepath.Join(e.dir, "agent.sock")
	os.WriteFile(sock, nil, 0o600)
	t.Setenv("SSH_AUTH_SOCK", sock)
	e.profile("ssh", "[ssh]\nkeys = [\"op://dev-{{machine}}/ssh/multiline\", \"op://dev-global/ssh/A\"]\n")

	if code := e.run("ssh-add"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := []string{
		"- len=" + itoa(len(sectest.MultilineValue)+1) + " sock=" + sock, // newline added
		"- len=" + itoa(len("S3CRET-A")+1) + " sock=" + sock,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("ssh-add calls:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if n := countPrefix(e.op.Calls(t), "inject"); n != 1 {
		t.Errorf("inject called %d times, want 1", n)
	}

	t.Setenv("SSH_AUTH_SOCK", "")
	if code := e.run("ssh-add"); code != 1 {
		t.Errorf("no agent: exit %d", code)
	}
}

func TestSSHAddMac1PasswordAgent(t *testing.T) {
	e := newEnv(t)
	o := e.opts(false, false)
	o.GOOS = "darwin"
	sock := OnePasswordAgentSocket(o.Home)
	os.MkdirAll(filepath.Dir(sock), 0o700)
	os.WriteFile(sock, nil, 0o600)
	t.Setenv("SSH_AUTH_SOCK", "")
	if code := Run([]string{"ssh-add"}, o); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	if !strings.Contains(e.stdout.String(), "isn't needed") || len(e.op.Calls(t)) != 0 {
		t.Errorf("out %q, op calls %v", e.stdout.String(), e.op.Calls(t))
	}
}

func TestStatusUnlocksNothing(t *testing.T) {
	e := newEnv(t)
	srv, hits := fakeRelay(t, http.StatusOK)
	e.relayAddr(srv.Listener.Addr().String())
	e.op.Set(t, "app_ok", "")
	if code := Run([]string{"status"}, e.opts(true, true)); code != 0 {
		t.Fatalf("exit %d: %s", code, e.stderr.String())
	}
	out := e.stdout.String()
	want := "  Secrets come from: 1Password on this machine (Touch ID on first use)\n\n" +
		"  1Password ✓ CLI integration on\n" +
		"  Relay     ✓ your laptop answers\n"
	if out != want {
		t.Errorf("status output:\n%s\nwant:\n%s", out, want)
	}
	if hits.Load() != 0 {
		t.Error("status sent a read to the relay")
	}
	for _, c := range e.op.Calls(t) {
		if strings.HasPrefix(c, "inject") || strings.HasPrefix(c, "signin") || strings.HasPrefix(c, "read") {
			t.Errorf("status ran op %s", c)
		}
	}
}

// TestPrintStatus: the first line says where the next read's secrets come
// from; the relay a Mac with working 1Password doesn't need is a note, not a
// problem.
func TestPrintStatus(t *testing.T) {
	down := fmt.Errorf("%w: connection refused", ErrRelayUnreachable)
	for _, tc := range []struct {
		name string
		u    Unlocks
		goos string
		want string
	}{
		{"laptop, relay off", Unlocks{OpInstalled: true, App: true, RelayAddr: "x:1", RelayErr: down}, "darwin",
			"  Secrets come from: 1Password on this machine (Touch ID on first use)\n\n" +
				"  1Password ✓ CLI integration on\n" +
				"  Relay     · not running (only your other machines need it)\n" +
				"              start it: dots relay install\n"},
		{"remote box through the relay", Unlocks{OpInstalled: true, RelayAddr: "x:1"}, "linux",
			"  Secrets come from: your laptop, through the relay (approve each read there)\n\n" +
				"  1Password · not signed in on this machine\n" +
				"  Relay     ✓ your laptop answers\n" +
				"  Password  · needs a terminal to ask for it\n"},
		{"nothing works", Unlocks{RelayAddr: "x:1", RelayErr: down}, "linux",
			"  Secrets come from: nowhere right now\n\n" +
				"  1Password ✗ the 1Password CLI isn't installed\n" +
				"              fix: dots apply\n" +
				"  Relay     ! your laptop's relay doesn't answer\n" +
				"              on the laptop: dots relay install\n" +
				"\n  1 broken, 1 to look at\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			printStatus(&b, tc.u, tc.goos)
			if b.String() != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", b.String(), tc.want)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	if got := ShellQuote("a'b"); got != `'a'\''b'` {
		t.Errorf("got %s", got)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestMissingHint(t *testing.T) {
	refs := []string{"op://dev-global/GitHub/GH_TOKEN", "op://dev-global/Railway/RAILWAY_API_TOKEN"}
	got := missingHint(`[ERROR] could not read secret 'op://dev-global/Railway/RAILWAY_API_TOKEN': "Railway" isn't an item in the "dev-global" vault`, refs)
	if !strings.Contains(got, `item "Railway" with field "RAILWAY_API_TOKEN" in vault "dev-global"`) || strings.Contains(got, "GitHub") {
		t.Errorf("hint for the named ref: %q", got)
	}
	if got := missingHint(`"dev-global" isn't a vault in this account`, refs[:1]); !strings.Contains(got, `item "GitHub"`) {
		t.Errorf("hint without a named ref: %q", got)
	}
	if got := missingHint("[ERROR] account is not signed in", refs); got != "" {
		t.Errorf("no hint when nothing is missing: %q", got)
	}
}
