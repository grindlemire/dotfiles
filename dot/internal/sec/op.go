package sec

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Op runs the 1Password CLI. Secret values only ever travel through op's
// stdout; refs go in on stdin, never in argv.
type Op struct {
	Bin string   // "op" or a path
	Env []string // added to the environment of every call (OP_SESSION_*)
}

// Available reports whether the op binary can be found.
func (o *Op) Available() bool {
	_, err := exec.LookPath(o.Bin)
	return err == nil
}

// WithSession returns a copy of o that passes token as OP_SESSION_<account>.
func (o *Op) WithSession(account, token string) *Op {
	env := append(append([]string(nil), o.Env...), "OP_SESSION_"+account+"="+token)
	return &Op{Bin: o.Bin, Env: env}
}

func (o *Op) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, o.Bin, args...)
	cmd.Env = append(os.Environ(), o.Env...)
	return cmd
}

// Whoami reports whether op is signed in right now (`op whoami` succeeds).
// stdin is empty so op can't stop to ask for a password.
func (o *Op) Whoami(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := o.command(ctx, "whoami")
	cmd.Stdin = nil
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run() == nil
}

// Account is one entry of `op account list --format=json`.
type Account struct {
	URL       string `json:"url"`
	Email     string `json:"email"`
	UserUUID  string `json:"user_uuid"`
	AccountID string `json:"account_uuid"`
	Shorthand string `json:"shorthand"`
}

// Accounts lists the accounts op knows on this machine.
func (o *Op) Accounts(ctx context.Context) ([]Account, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var out, errb bytes.Buffer
	cmd := o.command(ctx, "account", "list", "--format=json")
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("op account list: %v: %s", err, firstLine(errb.String()))
	}
	var accts []Account
	if s := bytes.TrimSpace(out.Bytes()); len(s) > 0 {
		if err := json.Unmarshal(s, &accts); err != nil {
			return nil, fmt.Errorf("op account list: unexpected output: %v", err)
		}
	}
	return accts, nil
}

// Signin runs `op signin --account <acct> --raw`. op asks for the password
// itself on the terminal (stdin and stderr pass through); the session token
// comes back on stdout and is returned.
func (o *Op) Signin(ctx context.Context, account string, stdin io.Reader, stderr io.Writer) (string, error) {
	var out bytes.Buffer
	cmd := o.command(ctx, "signin", "--account", account, "--raw")
	cmd.Stdin = stdin
	cmd.Stdout = &out
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return "", errors.New("1Password sign-in didn't work")
	}
	tok := strings.TrimSpace(out.String())
	if tok == "" || strings.ContainsAny(tok, " \n") {
		return "", errors.New("1Password sign-in gave no session")
	}
	return tok, nil
}

// Inject reads every ref in one `op inject` call, so a locked 1Password asks
// at most once. Refs go in through stdin as a template; values come back on
// stdout. Errors name refs, never values.
func (o *Op) Inject(ctx context.Context, refs []string) (map[string]string, error) {
	refs = dedupe(refs)
	if len(refs) == 0 {
		return map[string]string{}, nil
	}
	for _, r := range refs {
		if err := ValidateRef(r); err != nil {
			return nil, err
		}
	}
	nonce, err := newNonce()
	if err != nil {
		return nil, err
	}
	var tmpl bytes.Buffer
	for i, r := range refs {
		fmt.Fprintf(&tmpl, "%s:%d:begin\n{{ %s }}\n%s:%d:end\n", nonce, i, r, nonce, i)
	}
	var out, errb bytes.Buffer
	cmd := o.command(ctx, "inject")
	cmd.Stdin = &tmpl
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("1Password couldn't read %s: %s%s", strings.Join(refs, ", "), opMessage(errb.String(), err), missingHint(errb.String(), refs))
	}
	vals, err := parseInjected(out.String(), nonce, refs)
	out.Reset()
	return vals, err
}

func parseInjected(s, nonce string, refs []string) (map[string]string, error) {
	vals := make(map[string]string, len(refs))
	for i, r := range refs {
		begin := fmt.Sprintf("%s:%d:begin\n", nonce, i)
		end := fmt.Sprintf("\n%s:%d:end\n", nonce, i)
		b := strings.Index(s, begin)
		if b < 0 {
			return nil, fmt.Errorf("1Password returned no value for %s", r)
		}
		rest := s[b+len(begin):]
		e := strings.Index(rest, end)
		if e < 0 {
			return nil, fmt.Errorf("1Password returned no value for %s", r)
		}
		vals[r] = rest[:e]
	}
	return vals, nil
}

func newNonce() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "dots-" + hex.EncodeToString(b), nil
}

func dedupe(refs []string) []string {
	seen := make(map[string]bool, len(refs))
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

var (
	opMissing = regexp.MustCompile(`isn't an item|isn't a vault|isn't a field|does not have a field|could not find`)
	opRef     = regexp.MustCompile(`'(op://[^']+)'`)
)

// missingHint says what to make in 1Password when op's error says a vault,
// item or field doesn't exist: the ref op names, else every ref.
func missingHint(stderr string, refs []string) string {
	if !opMissing.MatchString(stderr) {
		return ""
	}
	if m := opRef.FindStringSubmatch(stderr); m != nil {
		refs = []string{m[1]}
	}
	var adds []string
	for _, r := range refs {
		parts := strings.SplitN(strings.TrimPrefix(r, "op://"), "/", 3)
		if len(parts) == 3 {
			adds = append(adds, fmt.Sprintf("item %q with field %q in vault %q", parts[1], parts[2], parts[0]))
		}
	}
	if len(adds) == 0 {
		return ""
	}
	return "\n  if it isn't in 1Password yet, add " + strings.Join(adds, "; ") + " (dots sec reads it from then on)"
}

// opMessage is op's own error line without its "[ERROR] <time>" prefix, or
// err when op printed nothing.
func opMessage(stderr string, err error) string {
	l := firstLine(stderr)
	if l == "" {
		return err.Error()
	}
	return opPrefix.ReplaceAllString(l, "")
}

var opPrefix = regexp.MustCompile(`^\[ERROR\] (\d{4}/\d\d/\d\d \d\d:\d\d:\d\d )?`)

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}
