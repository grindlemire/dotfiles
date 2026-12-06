// Package sectest has fake `op`, `tailscale` and `ssh-add` executables for
// the tests of dots sec and dots relay. Real 1Password and Tailscale are never
// touched.
//
// The fake op resolves op://vault/item/FIELD to "S3CRET-FIELD", except
// FIELD "multiline" (a three-line key without a final newline) and FIELD
// "quote" (a value with shell metacharacters). Tests assert that "S3CRET"
// never shows up in logs or errors.
package sectest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ValueMarker is in every fake secret value.
const ValueMarker = "S3CRET"

// MultilineValue and QuoteValue are the values of the special fields.
const (
	MultilineValue = "-----BEGIN KEY-----\nS3CRET-AAAA\n-----END KEY-----"
	QuoteValue     = "S3CRET it's \"q\" $HOME `x` \\n"
)

// Op is a fake op executable. Its behaviour is set by files in State:
//
//	whoami_ok   `op whoami` succeeds and inject is authorized
//	app_ok      inject is authorized (the 1Password app), whoami still fails
//	token       the session token signin prints; whoami and inject accept
//	            OP_SESSION_UUID1=<token>
//	no_accounts `op account list` prints []
//	fail_inject inject fails naming a ref
//
// Every call's argv is appended to State/calls (argv holds no values).
type Op struct {
	Bin   string
	State string
}

const opScript = `#!/bin/sh
STATE='@STATE@'
echo "$*" >> "$STATE/calls"
authorized() {
  [ -f "$STATE/whoami_ok" ] && return 0
  [ -f "$STATE/app_ok" ] && return 0
  if [ -f "$STATE/token" ] && [ -n "$OP_SESSION_UUID1" ] && [ "$OP_SESSION_UUID1" = "$(cat "$STATE/token")" ]; then
    return 0
  fi
  return 1
}
case "$1" in
whoami)
  if [ -f "$STATE/whoami_ok" ]; then echo "URL: acme.1password.com"; exit 0; fi
  if [ -f "$STATE/token" ] && [ -n "$OP_SESSION_UUID1" ] && [ "$OP_SESSION_UUID1" = "$(cat "$STATE/token")" ]; then
    echo "URL: acme.1password.com"; exit 0
  fi
  echo "[ERROR] account is not signed in" >&2; exit 1;;
account)
  if [ -f "$STATE/no_accounts" ]; then echo '[]'; exit 0; fi
  echo '[{"url":"acme.1password.com","email":"me@example.com","user_uuid":"UUID1","account_uuid":"ACC1"}]';;
signin)
  if [ "$2" != "--account" ] || [ "$3" != "UUID1" ] || [ "$4" != "--raw" ]; then echo "bad signin args" >&2; exit 2; fi
  echo "Enter the password for me@example.com at acme.1password.com: " >&2
  cat "$STATE/token"; touch "$STATE/signed_in";;
inject)
  if ! authorized; then echo "[ERROR] account is not signed in" >&2; exit 1; fi
  if [ -f "$STATE/fail_inject" ]; then echo "[ERROR] could not resolve item 'missing'" >&2; exit 1; fi
  awk '
  {
    line = $0
    b = index(line, "{{ op://")
    if (b > 0) {
      rest = substr(line, b + 3)
      e = index(rest, " }}")
      ref = substr(rest, 1, e - 1)
      n = split(ref, parts, "/")
      f = parts[n]
      if (f == "multiline") v = "-----BEGIN KEY-----\nS3CRET-AAAA\n-----END KEY-----"
      else if (f == "quote") v = "S3CRET it'"'"'s \"q\" $HOME ` + "`x`" + ` \\n"
      else v = "S3CRET-" f
      line = substr(line, 1, b - 1) v substr(rest, e + 3)
    }
    print line
  }';;
*)
  echo "fake op: unknown command $1" >&2; exit 2;;
esac
`

// NewOp writes a fake op into a new folder under dir. Set the behaviour with
// Set.
func NewOp(t testing.TB, dir string) *Op {
	t.Helper()
	state := filepath.Join(dir, "opstate")
	bin := filepath.Join(dir, "opbin")
	for _, d := range []string{state, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(bin, "op")
	write(t, path, strings.ReplaceAll(opScript, "@STATE@", state), 0o755)
	return &Op{Bin: path, State: state}
}

// Set creates (content != "") or creates empty the state file name.
func (o *Op) Set(t testing.TB, name, content string) {
	t.Helper()
	write(t, filepath.Join(o.State, name), content, 0o644)
}

// Clear removes the state file name.
func (o *Op) Clear(t testing.TB, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(o.State, name)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// Calls returns the argv lines op was called with.
func (o *Op) Calls(t testing.TB) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(o.State, "calls"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

// Has reports whether state file name exists.
func (o *Op) Has(name string) bool {
	_, err := os.Stat(filepath.Join(o.State, name))
	return err == nil
}

const sshAddScript = `#!/bin/sh
# Records the length of each key on stdin (never its content) and the socket.
n=$(wc -c | tr -d ' ')
echo "$* len=$n sock=$SSH_AUTH_SOCK" >> '@LOG@'
`

// NewSSHAdd writes a fake ssh-add into binDir. Each call appends
// "<args> len=<bytes on stdin> sock=<SSH_AUTH_SOCK>" to the returned log.
func NewSSHAdd(t testing.TB, binDir string) (logPath string) {
	t.Helper()
	logPath = filepath.Join(binDir, "ssh-add.log")
	write(t, filepath.Join(binDir, "ssh-add"), strings.ReplaceAll(sshAddScript, "@LOG@", logPath), 0o755)
	return logPath
}

const tailscaleScript = `#!/bin/sh
STATE='@STATE@'
echo "$*" >> "$STATE/calls"
case "$1" in
ip)
  cat "$STATE/ip" 2>/dev/null || echo 127.0.0.1;;
status)
  cat "$STATE/status";;
whois)
  f="$STATE/whois"
  [ -f "$f" ] || { echo "no match for IP" >&2; exit 1; }
  cat "$f";;
*)
  echo "fake tailscale: unknown command $1" >&2; exit 2;;
esac
`

// Tailscale is a fake tailscale CLI: `ip` prints State/ip (default
// 127.0.0.1), `status` prints State/status, `whois` prints State/whois or
// fails when it's missing.
type Tailscale struct {
	Bin   string
	State string
}

// NewTailscale writes a fake tailscale into binDir.
func NewTailscale(t testing.TB, binDir, stateDir string) *Tailscale {
	t.Helper()
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(binDir, "tailscale")
	write(t, path, strings.ReplaceAll(tailscaleScript, "@STATE@", stateDir), 0o755)
	return &Tailscale{Bin: path, State: stateDir}
}

// Set writes state file name.
func (ts *Tailscale) Set(t testing.TB, name, content string) {
	t.Helper()
	write(t, filepath.Join(ts.State, name), content, 0o644)
}

// Clear removes state file name.
func (ts *Tailscale) Clear(t testing.TB, name string) {
	t.Helper()
	if err := os.Remove(filepath.Join(ts.State, name)); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// StatusJSON is a `tailscale status --json` body for a running node owned
// by login.
func StatusJSON(state, login string) string {
	return `{"BackendState":"` + state + `","Self":{"UserID":42,"HostName":"laptop","Tags":null},` +
		`"User":{"42":{"ID":42,"LoginName":"` + login + `","DisplayName":"Me"},"7":{"ID":7,"LoginName":"other@example.com"}}}`
}

// WhoisJSON is a `tailscale whois --json` body for host owned by login,
// with tags (none if empty).
func WhoisJSON(host, login string, tags ...string) string {
	t := "null"
	if len(tags) > 0 {
		t = `["` + strings.Join(tags, `","`) + `"]`
	}
	return `{"Node":{"ID":1,"Name":"` + host + `.example.com.","ComputedName":"` + host + `","Tags":` + t +
		`,"Hostinfo":{"Hostname":"` + host + `"}},"UserProfile":{"ID":42,"LoginName":"` + login + `","DisplayName":"Me"},"CapMap":{}}`
}

// PrependPath puts dir first on PATH for the rest of the test.
func PrependPath(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func write(t testing.TB, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}
