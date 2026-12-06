package sec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Method is how a read was unlocked.
type Method string

const (
	MethodLocal   Method = "local op"             // op signed in already, or the 1Password app (Touch ID)
	MethodSession Method = "cached op session"    // token from an earlier `op signin`
	MethodRelay   Method = "relay"                // dots relay on the laptop
	MethodSignin  Method = "op signin (password)" // password typed here
)

// Resolver reads refs with the first unlock method that works:
//  1. local op usable without a password (signed in, a cached session token,
//     or the 1Password app integration, which asks for Touch ID itself);
//  2. the relay on the laptop;
//  3. `op signin` with the password typed on this terminal.
type Resolver struct {
	Op              *Op    // nil when op isn't installed
	RelayAddr       string // "" when no relay is configured
	RuntimeDir      string // where the op session token is cached
	Stdin           io.Reader
	StdinIsTerminal bool
	Stderr          io.Writer // notes and op's password prompt
	AppIntegration  func() bool
	Relay           *RelayClient // defaults to NewRelayClient(RelayAddr)
}

// SessionFile is the cached op session token: "<user uuid>\n<token>\n".
func (r *Resolver) SessionFile() string {
	if r.RuntimeDir == "" {
		return ""
	}
	return filepath.Join(r.RuntimeDir, "op-session")
}

func (r *Resolver) note(format string, args ...any) {
	if r.Stderr != nil {
		fmt.Fprintf(r.Stderr, "dots sec: "+format+"\n", args...)
	}
}

func (r *Resolver) relay() *RelayClient {
	if r.Relay == nil {
		r.Relay = NewRelayClient(r.RelayAddr)
	}
	return r.Relay
}

// cachedSession returns an Op carrying the cached session token, if one is
// cached and op still accepts it. A rejected token file is removed (dots wrote
// it).
func (r *Resolver) cachedSession(ctx context.Context) *Op {
	path := r.SessionFile()
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	acct, tok, ok := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if !ok || acct == "" || tok == "" {
		return nil
	}
	op := r.Op.WithSession(acct, strings.TrimSpace(tok))
	if op.Whoami(ctx) {
		return op
	}
	os.Remove(path)
	return nil
}

func (r *Resolver) saveSession(acct, tok string) error {
	path := r.SessionFile()
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := io.WriteString(f, acct+"\n"+tok+"\n"); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Read returns the value of every ref and the method that unlocked them.
func (r *Resolver) Read(ctx context.Context, refs []string) (map[string]string, Method, error) {
	refs = dedupe(refs)
	if len(refs) == 0 {
		return map[string]string{}, "", nil
	}
	var why []string
	haveOp := r.Op != nil && r.Op.Available()

	// 1. Local op without a password.
	if haveOp {
		if r.Op.Whoami(ctx) {
			v, err := r.Op.Inject(ctx, refs)
			return v, MethodLocal, err
		}
		if op := r.cachedSession(ctx); op != nil {
			v, err := op.Inject(ctx, refs)
			return v, MethodSession, err
		}
		if r.AppIntegration != nil && r.AppIntegration() {
			v, err := r.Op.Inject(ctx, refs)
			return v, MethodLocal, err
		}
		why = append(why, "op is not signed in and the 1Password app integration is off")
	} else {
		why = append(why, "op is not installed")
	}

	// 2. The relay on the laptop.
	if r.RelayAddr != "" {
		v, err := r.relay().Read(ctx, refs)
		switch {
		case err == nil:
			return v, MethodRelay, nil
		case errors.Is(err, ErrRelayUnreachable), errors.Is(err, ErrRelayForbidden):
			why = append(why, err.Error())
			if haveOp {
				r.note("%v; trying op signin", err)
			}
		default:
			return nil, MethodRelay, err
		}
	} else {
		why = append(why, "no relay configured ([relay] addr in dot.toml)")
	}

	// 3. op signin with the password, typed here.
	if !haveOp {
		return nil, "", fmt.Errorf("no way to unlock 1Password: %s", strings.Join(why, "; "))
	}
	if !r.StdinIsTerminal {
		why = append(why, "op signin needs a terminal to ask for the password")
		return nil, "", fmt.Errorf("no way to unlock 1Password: %s", strings.Join(why, "; "))
	}
	acct, err := r.pickAccount(ctx)
	if err != nil {
		return nil, MethodSignin, err
	}
	tok, err := r.Op.Signin(ctx, acct, r.Stdin, r.Stderr)
	if err != nil {
		return nil, MethodSignin, err
	}
	if err := r.saveSession(acct, tok); err != nil {
		r.note("could not cache the op session in %s: %v", r.RuntimeDir, err)
	}
	v, err := r.Op.WithSession(acct, tok).Inject(ctx, refs)
	return v, MethodSignin, err
}

// pickAccount chooses the account to sign in to: the one matching
// $OP_ACCOUNT, else the only (or first) account op knows.
func (r *Resolver) pickAccount(ctx context.Context) (string, error) {
	accts, err := r.Op.Accounts(ctx)
	if err != nil {
		return "", err
	}
	if len(accts) == 0 {
		return "", errors.New("op knows no 1Password account on this machine; run `op account add` once, then retry")
	}
	if want := os.Getenv("OP_ACCOUNT"); want != "" {
		for _, a := range accts {
			if want == a.UserUUID || want == a.AccountID || want == a.Shorthand || want == a.Email ||
				want == a.URL || strings.TrimPrefix(a.URL, "https://") == want {
				return a.UserUUID, nil
			}
		}
		return "", fmt.Errorf("OP_ACCOUNT=%s matches no account in `op account list`", want)
	}
	return accts[0].UserUUID, nil
}

// StatusLine is one line of `dots sec status`.
type StatusLine struct {
	Method    Method
	Available bool
	Detail    string
}

// Status reports which unlock methods are usable now, in order, without
// unlocking anything (no Touch ID, no password, no secret read).
func (r *Resolver) Status(ctx context.Context) []StatusLine {
	var out []StatusLine
	haveOp := r.Op != nil && r.Op.Available()
	// Same order as Read.
	if !haveOp {
		out = append(out, StatusLine{MethodLocal, false, "op is not installed"})
	} else {
		if r.Op.Whoami(ctx) {
			out = append(out, StatusLine{MethodLocal, true, "op is signed in"})
		} else {
			out = append(out, StatusLine{MethodLocal, false, "op is not signed in"})
		}
		if r.cachedSession(ctx) != nil {
			out = append(out, StatusLine{MethodSession, true, "cached session token is still accepted"})
		} else {
			out = append(out, StatusLine{MethodSession, false, "no valid cached session"})
		}
		if r.AppIntegration != nil && r.AppIntegration() {
			out = append(out, StatusLine{MethodLocal, true, "1Password app integration is on (Touch ID on first read)"})
		} else {
			out = append(out, StatusLine{MethodLocal, false, "1Password app integration not detected"})
		}
	}
	if r.RelayAddr == "" {
		out = append(out, StatusLine{MethodRelay, false, "no [relay] addr in dot.toml"})
	} else if err := r.relay().Health(ctx); err != nil {
		out = append(out, StatusLine{MethodRelay, false, fmt.Sprintf("%s: %v", r.RelayAddr, err)})
	} else {
		out = append(out, StatusLine{MethodRelay, true, r.RelayAddr + " answers (reads still need its approval)"})
	}
	switch {
	case !haveOp:
		out = append(out, StatusLine{MethodSignin, false, "op is not installed"})
	case !r.StdinIsTerminal:
		out = append(out, StatusLine{MethodSignin, false, "needs a terminal"})
	default:
		accts, err := r.Op.Accounts(ctx)
		switch {
		case err != nil:
			out = append(out, StatusLine{MethodSignin, false, err.Error()})
		case len(accts) == 0:
			out = append(out, StatusLine{MethodSignin, false, "no account added (`op account add`)"})
		default:
			out = append(out, StatusLine{MethodSignin, true, "asks for the password"})
		}
	}
	return out
}

// AppIntegrationOn guesses, without prompting, whether the 1Password desktop
// app's CLI integration is on (then op asks the app, which uses Touch ID).
// $DOT_SEC_OP_APP=1 or 0 overrides the guess. Otherwise it reads the app's
// settings file for "developers.cliSharedLockState.enabled".
func AppIntegrationOn() bool {
	switch os.Getenv("DOT_SEC_OP_APP") {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	}
	home, _ := os.UserHomeDir()
	if h := os.Getenv("HOME"); h != "" {
		home = h
	}
	var path string
	switch runtime.GOOS {
	case "darwin":
		path = filepath.Join(home, "Library", "Group Containers", "2BUA8C4S2C.com.1password",
			"Library", "Application Support", "1Password", "Data", "settings", "settings.json")
	default:
		path = filepath.Join(home, ".config", "1Password", "settings", "settings.json")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var settings map[string]any
	if json.Unmarshal(b, &settings) != nil {
		return false
	}
	on, _ := settings["developers.cliSharedLockState.enabled"].(bool)
	return on
}
