package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// macTailscale is the CLI inside the Mac app, used when `tailscale` isn't on
// PATH.
const macTailscale = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"

// tailscaleBin finds the Tailscale CLI.
func tailscaleBin() (string, error) {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p, nil
	}
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat(macTailscale); err == nil {
			return macTailscale, nil
		}
	}
	return "", errors.New("the tailscale CLI was not found (install Tailscale, or put `tailscale` on PATH)")
}

func tailscale(ctx context.Context, args ...string) ([]byte, error) {
	bin, err := tailscaleBin()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		return nil, fmt.Errorf("tailscale %s: %v: %s", args[0], err, msg)
	}
	return out.Bytes(), nil
}

// tailnetIPv4 is this machine's tailnet IPv4 address (`tailscale ip -4`).
func tailnetIPv4(ctx context.Context) (string, error) {
	out, err := tailscale(ctx, "ip", "-4")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(out), "\n") {
		ip := net.ParseIP(strings.TrimSpace(line))
		if ip != nil && ip.To4() != nil {
			return ip.String(), nil
		}
	}
	return "", errors.New("tailscale ip -4 printed no IPv4 address")
}

// Self is what the relay needs to know about this machine.
type Self struct {
	Login string // the machine owner's login name
	Tags  []string
}

type statusJSON struct {
	BackendState string
	Self         *struct {
		UserID int64
		Tags   []string
	}
	User map[string]struct {
		LoginName string
	}
}

// tailscaleSelf reads `tailscale status --json` and fails unless Tailscale is
// running.
func tailscaleSelf(ctx context.Context) (Self, error) {
	out, err := tailscale(ctx, "status", "--json")
	if err != nil {
		return Self{}, err
	}
	return parseStatus(out)
}

func parseStatus(out []byte) (Self, error) {
	var st statusJSON
	if err := json.Unmarshal(out, &st); err != nil {
		return Self{}, fmt.Errorf("tailscale status --json: %v", err)
	}
	if st.BackendState != "Running" {
		return Self{}, fmt.Errorf("Tailscale is not up (state %q); run `tailscale up`", st.BackendState)
	}
	if st.Self == nil {
		return Self{}, errors.New("tailscale status --json has no Self")
	}
	u, ok := st.User[strconv.FormatInt(st.Self.UserID, 10)]
	if !ok || u.LoginName == "" {
		return Self{}, fmt.Errorf("tailscale status --json: no login for user %d", st.Self.UserID)
	}
	return Self{Login: u.LoginName, Tags: st.Self.Tags}, nil
}

// Caller is who Tailscale says is on the other end of a connection.
type Caller struct {
	Login string
	Host  string
	Tags  []string
}

type whoisJSON struct {
	Node *struct {
		Name         string
		ComputedName string
		Tags         []string
		Hostinfo     struct {
			Hostname string
		}
	}
	UserProfile *struct {
		LoginName string
	}
}

// tailscaleWhois asks Tailscale who owns addr (an IP or IP:port).
func tailscaleWhois(ctx context.Context, addr string) (Caller, error) {
	out, err := tailscale(ctx, "whois", "--json", addr)
	if err != nil {
		return Caller{}, err
	}
	return parseWhois(out)
}

func parseWhois(out []byte) (Caller, error) {
	var w whoisJSON
	if err := json.Unmarshal(out, &w); err != nil {
		return Caller{}, fmt.Errorf("tailscale whois --json: %v", err)
	}
	if w.Node == nil || w.UserProfile == nil {
		return Caller{}, errors.New("tailscale whois --json: no node or user")
	}
	host := w.Node.ComputedName
	if host == "" {
		host, _, _ = strings.Cut(strings.TrimSuffix(w.Node.Name, "."), ".")
	}
	if host == "" {
		host = w.Node.Hostinfo.Hostname
	}
	return Caller{Login: w.UserProfile.LoginName, Host: host, Tags: w.Node.Tags}, nil
}
