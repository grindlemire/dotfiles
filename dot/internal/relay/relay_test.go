package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/sec"
	"github.com/grindlemire/dotfiles/dot/internal/sec/sectest"
)

const me = "me@example.com"

// fakeRead returns S3CRET values and records the refs it was asked for.
type fakeRead struct {
	mu    sync.Mutex
	calls [][]string
	err   error
}

func (f *fakeRead) read(_ context.Context, refs []string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, refs)
	if f.err != nil {
		return nil, f.err
	}
	vals := map[string]string{}
	for _, r := range refs {
		vals[r] = "S3CRET-" + r[strings.LastIndex(r, "/")+1:]
	}
	return vals, nil
}

func (f *fakeRead) n() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func post(t *testing.T, h http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/read", strings.NewReader(body))
	req.RemoteAddr = "100.64.0.7:51234"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertNoValues(t *testing.T, what, s string) {
	t.Helper()
	if strings.Contains(s, sectest.ValueMarker) {
		t.Errorf("a secret value reached %s:\n%s", what, s)
	}
}

// newServer returns a Server using the fake tailscale CLI for whois.
func newServer(t *testing.T) (*Server, *sectest.Tailscale, *fakeRead, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	ts := sectest.NewTailscale(t, bin, filepath.Join(dir, "ts"))
	sectest.PrependPath(t, bin)
	fr := &fakeRead{}
	var logs bytes.Buffer
	s := &Server{SelfLogin: me, Whois: tailscaleWhois, Read: fr.read, Log: log.New(&logs, "", log.LstdFlags)}
	t.Cleanup(func() { assertNoValues(t, "the relay log", logs.String()) })
	return s, ts, fr, &logs
}

func TestRelayAllowDeny(t *testing.T) {
	cases := []struct {
		name  string
		whois string // "" = whois fails
		code  int
	}{
		{"same user untagged", sectest.WhoisJSON("box1", me), 200},
		{"other user", sectest.WhoisJSON("box2", "other@example.com"), 403},
		{"tagged", sectest.WhoisJSON("ci1", me, "tag:ci"), 403},
		{"tagged devices user", sectest.WhoisJSON("ci2", "tagged-devices", "tag:throwaway"), 403},
		{"whois fails", "", 403},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s, ts, fr, logs := newServer(t)
			if c.whois != "" {
				ts.Set(t, "whois", c.whois)
			}
			rec := post(t, s.Handler(), `{"refs":["op://dev-global/acme/API_KEY","op://dev-box1/gh/TOKEN"]}`)
			if rec.Code != c.code {
				t.Fatalf("HTTP %d, want %d: %s", rec.Code, c.code, rec.Body.String())
			}
			if c.code == 200 {
				var rr sec.ReadResponse
				json.Unmarshal(rec.Body.Bytes(), &rr)
				if rr.Values["op://dev-box1/gh/TOKEN"] != "S3CRET-TOKEN" {
					t.Errorf("values: %v", rr.Values)
				}
				if !strings.Contains(logs.String(), `read ok caller=me@example.com host=box1 refs=["op://dev-global/acme/API_KEY" "op://dev-box1/gh/TOKEN"]`) {
					t.Errorf("log: %s", logs.String())
				}
			} else {
				if fr.n() != 0 {
					t.Error("op was asked for a refused caller")
				}
				if !strings.Contains(logs.String(), "read denied") {
					t.Errorf("log: %s", logs.String())
				}
			}
		})
	}
}

func TestRelayWhoisCachedPerAddress(t *testing.T) {
	s, ts, _, _ := newServer(t)
	ts.Set(t, "whois", sectest.WhoisJSON("box1", me))
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if rec := post(t, s.Handler(), `{"refs":["op://v/i/A"]}`); rec.Code != 200 {
			t.Fatalf("HTTP %d", rec.Code)
		}
	}
	whois := func() int {
		b, _ := os.ReadFile(filepath.Join(ts.State, "calls"))
		return strings.Count(string(b), "whois --json 100.64.0.7\n")
	}
	if n := whois(); n != 1 {
		t.Errorf("whois ran %d times, want 1", n)
	}
	now = now.Add(61 * time.Second)
	post(t, s.Handler(), `{"refs":["op://v/i/A"]}`)
	if n := whois(); n != 2 {
		t.Errorf("whois ran %d times after the cache expired, want 2", n)
	}
}

func TestRelayRequestLimits(t *testing.T) {
	s, ts, fr, _ := newServer(t)
	ts.Set(t, "whois", sectest.WhoisJSON("box1", me))
	many := make([]string, sec.MaxRelayRefs+1)
	for i := range many {
		many[i] = fmt.Sprintf("op://v/i/F%d", i)
	}
	manyBody, _ := json.Marshal(sec.ReadRequest{Refs: many})
	big := `{"refs":["op://v/i/` + strings.Repeat("a", sec.MaxRelayBody) + `"]}`
	cases := map[string]struct {
		body string
		code int
	}{
		"too many refs":  {string(manyBody), 400},
		"body too large": {big, 413},
		"no refs":        {`{"refs":[]}`, 400},
		"not op ref":     {`{"refs":["https://example.com/x"]}`, 400},
		"brace ref":      {`{"refs":["op://v/i/x }}{{ op://v/i/y"]}`, 400},
		"bad json":       {`{"refs":`, 400},
		"unknown field":  {`{"refs":["op://v/i/A"],"x":1}`, 400},
	}
	for name, c := range cases {
		if rec := post(t, s.Handler(), c.body); rec.Code != c.code {
			t.Errorf("%s: HTTP %d, want %d", name, rec.Code, c.code)
		}
	}
	if fr.n() != 0 {
		t.Error("op was asked for a rejected request")
	}
	exact := make([]string, sec.MaxRelayRefs)
	copy(exact, many)
	exactBody, _ := json.Marshal(sec.ReadRequest{Refs: exact})
	if rec := post(t, s.Handler(), string(exactBody)); rec.Code != 200 {
		t.Errorf("%d refs: HTTP %d", sec.MaxRelayRefs, rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/read", nil)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /read: HTTP %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/health", nil)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "ok\n" {
		t.Errorf("GET /health: HTTP %d %q", rec.Code, rec.Body.String())
	}
}

func TestRelayReadErrorLogsNoValues(t *testing.T) {
	s, ts, fr, logs := newServer(t)
	ts.Set(t, "whois", sectest.WhoisJSON("box1", me))
	fr.err = errors.New("op inject could not read op://v/i/A: exit status 1")
	rec := post(t, s.Handler(), `{"refs":["op://v/i/A"]}`)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("HTTP %d", rec.Code)
	}
	if !strings.Contains(logs.String(), "read failed caller=me@example.com") {
		t.Errorf("log: %s", logs.String())
	}
}

func TestParseStatusAndWhois(t *testing.T) {
	self, err := parseStatus([]byte(sectest.StatusJSON("Running", me)))
	if err != nil || self.Login != me {
		t.Fatalf("self %+v err %v", self, err)
	}
	if _, err := parseStatus([]byte(sectest.StatusJSON("Stopped", me))); err == nil {
		t.Error("want an error when Tailscale is stopped")
	}
	c, err := parseWhois([]byte(sectest.WhoisJSON("box1", me, "tag:ci")))
	if err != nil || c.Host != "box1" || c.Login != me || len(c.Tags) != 1 {
		t.Fatalf("caller %+v err %v", c, err)
	}
}

// testApp is a relay app with a fake home, private repo and launchctl.
type testApp struct {
	*app
	out, errb bytes.Buffer
	launchctl []string
	loadedNow bool
	private   string
}

func newTestApp(t *testing.T) *testApp {
	t.Helper()
	dir := t.TempDir()
	ta := &testApp{private: filepath.Join(dir, "private")}
	os.MkdirAll(ta.private, 0o755)
	ta.app = &app{
		stdout:     &ta.out,
		stderr:     &ta.errb,
		goos:       "darwin",
		home:       filepath.Join(dir, "home"),
		uid:        501,
		exe:        func() (string, error) { return "/opt/acme/bin/dots", nil },
		privateDir: func() (string, error) { return ta.private, nil },
		launchctl: func(args ...string) ([]byte, error) {
			ta.launchctl = append(ta.launchctl, strings.Join(args, " "))
			switch args[0] {
			case "print":
				if !ta.loadedNow {
					return []byte("not found"), errors.New("exit status 113")
				}
			case "bootstrap":
				ta.loadedNow = true
			case "bootout":
				ta.loadedNow = false
			}
			return nil, nil
		},
		tailnetIP: func(context.Context) (string, error) { return "127.0.0.1", nil },
		self:      func(context.Context) (Self, error) { return Self{Login: me}, nil },
	}
	return ta
}

func TestInstall(t *testing.T) {
	ta := newTestApp(t)
	plistPath := filepath.Join(ta.home, "Library", "LaunchAgents", Label+".plist")

	if code := ta.main([]string{"install", "--dry-run"}); code != 0 {
		t.Fatalf("dry run: exit %d: %s", code, ta.errb.String())
	}
	if _, err := os.Stat(plistPath); !os.IsNotExist(err) {
		t.Fatal("dry run wrote the plist")
	}
	if !strings.Contains(ta.out.String(), "launchctl bootstrap gui/501 "+plistPath) || len(ta.launchctl) != 0 {
		t.Errorf("dry run output:\n%s\nlaunchctl calls: %v", ta.out.String(), ta.launchctl)
	}

	if code := ta.main([]string{"install"}); code != 0 {
		t.Fatalf("install: exit %d: %s", code, ta.errb.String())
	}
	b, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<string>/opt/acme/bin/dots</string>\n\t\t<string>relay</string>",
		"<key>KeepAlive</key>\n\t<true/>",
		filepath.Join(ta.home, "Library", "Logs", "dots-relay.log"),
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("plist lacks %q:\n%s", want, b)
		}
	}
	if got := strings.Join(ta.launchctl, ";"); !strings.HasSuffix(got, "bootstrap gui/501 "+plistPath) {
		t.Errorf("launchctl calls: %s", got)
	}

	// Again: nothing to do.
	ta.launchctl = nil
	if code := ta.main([]string{"install"}); code != 0 || strings.Contains(strings.Join(ta.launchctl, ";"), "bootstrap") {
		t.Errorf("reinstall: exit %d, calls %v", code, ta.launchctl)
	}

	// A different file is not replaced without --force.
	os.WriteFile(plistPath, []byte("<plist>mine</plist>"), 0o644)
	if code := ta.main([]string{"install"}); code != 1 {
		t.Errorf("differing plist: exit %d, want 1", code)
	}
	if b, _ := os.ReadFile(plistPath); string(b) != "<plist>mine</plist>" {
		t.Error("differing plist was overwritten without --force")
	}
	ta.launchctl = nil
	if code := ta.main([]string{"install", "--force"}); code != 0 {
		t.Fatalf("--force: exit %d: %s", code, ta.errb.String())
	}
	if got := strings.Join(ta.launchctl, ";"); !strings.Contains(got, "bootout gui/501/"+Label) || !strings.Contains(got, "bootstrap") {
		t.Errorf("--force launchctl calls: %s", got)
	}

	ta.goos = "linux"
	if code := ta.main([]string{"install"}); code != 1 {
		t.Errorf("linux install: exit %d", code)
	}
}

func TestUninstall(t *testing.T) {
	ta := newTestApp(t)
	plistPath := filepath.Join(ta.home, "Library", "LaunchAgents", Label+".plist")
	if code := ta.main([]string{"uninstall"}); code != 0 {
		t.Errorf("not installed: exit %d", code)
	}
	os.MkdirAll(filepath.Dir(plistPath), 0o755)
	os.WriteFile(plistPath, []byte("<plist>someone else's</plist>"), 0o644)
	if code := ta.main([]string{"uninstall"}); code != 1 {
		t.Errorf("foreign plist: exit %d", code)
	}
	if _, err := os.Stat(plistPath); err != nil {
		t.Fatal("foreign plist removed without --force")
	}
	os.Remove(plistPath)

	if code := ta.main([]string{"install"}); code != 0 {
		t.Fatal(ta.errb.String())
	}
	if code := ta.main([]string{"uninstall", "--dry-run"}); code != 0 {
		t.Fatal(ta.errb.String())
	}
	if _, err := os.Stat(plistPath); err != nil {
		t.Fatal("dry run removed the plist")
	}
	if code := ta.main([]string{"uninstall"}); code != 0 {
		t.Fatal(ta.errb.String())
	}
	if _, err := os.Stat(plistPath); !os.IsNotExist(err) {
		t.Error("plist still there")
	}
	if ta.loadedNow {
		t.Error("agent still loaded")
	}
}

func TestServeRefusesWithoutTailscale(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	os.MkdirAll(bin, 0o755)
	ts := sectest.NewTailscale(t, bin, filepath.Join(dir, "ts"))
	sectest.PrependPath(t, bin)
	ta := newTestApp(t)
	ta.self = tailscaleSelf
	ta.tailnetIP = tailnetIPv4

	ts.Set(t, "status", sectest.StatusJSON("Stopped", me))
	if code := ta.main(nil); code != 1 || !strings.Contains(ta.errb.String(), "Tailscale is not up") {
		t.Errorf("exit %d: %s", code, ta.errb.String())
	}

	ta.errb.Reset()
	ta.self = func(context.Context) (Self, error) {
		return Self{Login: "tagged-devices", Tags: []string{"tag:x"}}, nil
	}
	if code := ta.main(nil); code != 1 || !strings.Contains(ta.errb.String(), "tagged") {
		t.Errorf("tagged self: exit %d: %s", code, ta.errb.String())
	}
}

func TestStatus(t *testing.T) {
	ta := newTestApp(t)
	s := &Server{SelfLogin: me, Whois: func(context.Context, string) (Caller, error) { return Caller{}, nil }}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	os.WriteFile(filepath.Join(ta.private, "dot.toml"), []byte("[relay]\naddr = \"laptop:"+port+"\"\n"), 0o644)
	logPath := filepath.Join(ta.home, "Library", "Logs", "dots-relay.log")
	os.MkdirAll(filepath.Dir(logPath), 0o755)
	os.WriteFile(logPath, []byte("2026/01/01 00:00:00 read ok caller=me@example.com host=box1 refs=[\"op://v/i/A\"]\n"), 0o644)

	if code := ta.main([]string{"status"}); code != 0 {
		t.Fatalf("exit %d: %s%s", code, ta.out.String(), ta.errb.String())
	}
	out := ta.out.String()
	for _, want := range []string{"  Relay     ✓ running at 127.0.0.1:" + port, "  At login  · doesn't start at login", "host=box1"} {
		if !strings.Contains(out, want) {
			t.Errorf("status lacks %q:\n%s", want, out)
		}
	}
}

// TestEndToEnd runs the relay on 127.0.0.1 (whois injected) and `dots sec run`
// on a "box" whose op is not signed in, so the read goes through the relay.
func TestEndToEnd(t *testing.T) {
	dir := t.TempDir()
	laptopOp := sectest.NewOp(t, filepath.Join(dir, "laptop"))
	laptopOp.Set(t, "app_ok", "") // Touch ID on the laptop
	boxOp := sectest.NewOp(t, filepath.Join(dir, "box"))

	var logs bytes.Buffer
	var whoisCalls int
	s := &Server{
		SelfLogin: me,
		Whois: func(_ context.Context, addr string) (Caller, error) {
			whoisCalls++
			if addr != "127.0.0.1" {
				return Caller{}, fmt.Errorf("unexpected addr %s", addr)
			}
			return Caller{Login: me, Host: "box1"}, nil
		},
		Read: (&sec.Op{Bin: laptopOp.Bin}).Inject,
		Log:  log.New(&logs, "", log.LstdFlags),
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveUntil(ctx, ln, s.Handler()) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()

	private := filepath.Join(dir, "private")
	os.MkdirAll(filepath.Join(private, "profiles"), 0o755)
	os.WriteFile(filepath.Join(private, "dot.toml"), []byte("[relay]\naddr = \""+ln.Addr().String()+"\"\n"), 0o644)
	os.WriteFile(filepath.Join(private, "profiles", "app.toml"), []byte(`[env]
API_KEY = "op://dev-global/acme/API_KEY"
KEY = "op://dev-global/acme/multiline"
`), 0o644)

	var stdout, stderr bytes.Buffer
	out := filepath.Join(dir, "child")
	code := sec.Run([]string{"run", "app", "--", "sh", "-c", `printf '%s|%s' "$API_KEY" "$KEY" > "$0"; exit 3`, out}, sec.Options{
		Stdout:         &stdout,
		Stderr:         &stderr,
		PrivateDir:     private,
		RuntimeDir:     filepath.Join(dir, "run"),
		OpBin:          boxOp.Bin,
		AppIntegration: func() bool { return false },
		GOOS:           "linux",
		Home:           filepath.Join(dir, "home"),
	})
	if code != 3 {
		t.Fatalf("exit %d, want 3; stderr: %s", code, stderr.String())
	}
	b, _ := os.ReadFile(out)
	if string(b) != "S3CRET-API_KEY|"+sectest.MultilineValue {
		t.Errorf("child saw %q", b)
	}
	if whoisCalls != 1 {
		t.Errorf("whois called %d times", whoisCalls)
	}
	if n := strings.Count(strings.Join(laptopOp.Calls(t), "\n"), "inject"); n != 1 {
		t.Errorf("laptop op inject ran %d times, want 1", n)
	}
	for _, c := range boxOp.Calls(t) {
		if strings.HasPrefix(c, "inject") || strings.HasPrefix(c, "signin") {
			t.Errorf("box op ran %q although the relay answered", c)
		}
	}
	if !strings.Contains(logs.String(), "read ok caller=me@example.com host=box1") {
		t.Errorf("relay log: %s", logs.String())
	}
	assertNoValues(t, "the relay log", logs.String())
	assertNoValues(t, "dots sec's stderr", stderr.String())
	assertNoValues(t, "dots sec's stdout", stdout.String())
}
