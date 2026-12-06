package sec

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Profile is one profiles/<name>.toml file from the private repo.
type Profile struct {
	Name string
	Env  map[string]string // ENV_NAME -> op:// ref, {{machine}} already replaced
	SSH  []string          // op:// refs of private keys for ssh-add
}

// EnvNames returns the profile's variable names in sorted order.
func (p *Profile) EnvNames() []string {
	names := make([]string, 0, len(p.Env))
	for n := range p.Env {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

type profileFile struct {
	Env map[string]string `toml:"env"`
	SSH struct {
		Keys []string `toml:"keys"`
	} `toml:"ssh"`
}

var (
	profileNameRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	envNameRE     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ProfilePath is where profile name lives in the private repo.
func ProfilePath(privateDir, name string) string {
	return filepath.Join(privateDir, "profiles", name+".toml")
}

// LoadProfile reads <privateDir>/profiles/<name>.toml, replaces {{machine}} in
// its refs and checks every ref.
func LoadProfile(privateDir, name string) (*Profile, error) {
	if !profileNameRE.MatchString(name) {
		return nil, fmt.Errorf("bad profile name %q: use letters, digits, '.', '_' and '-'", name)
	}
	path := ProfilePath(privateDir, name)
	var pf profileFile
	md, err := toml.DecodeFile(path, &pf)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("no profile %q: %s does not exist", name, path)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if und := md.Undecoded(); len(und) > 0 {
		keys := make([]string, len(und))
		for i, k := range und {
			keys[i] = k.String()
		}
		return nil, fmt.Errorf("%s: unknown keys %s (expected [env] and [ssh] keys)", path, strings.Join(keys, ", "))
	}
	m := Machine()
	p := &Profile{Name: name, Env: map[string]string{}}
	for k, ref := range pf.Env {
		if !envNameRE.MatchString(k) {
			return nil, fmt.Errorf("%s: [env] %q is not a valid environment variable name", path, k)
		}
		ref = ExpandMachine(ref, m)
		if err := ValidateRef(ref); err != nil {
			return nil, fmt.Errorf("%s: [env] %s: %w", path, k, err)
		}
		p.Env[k] = ref
	}
	for i, ref := range pf.SSH.Keys {
		ref = ExpandMachine(ref, m)
		if err := ValidateRef(ref); err != nil {
			return nil, fmt.Errorf("%s: [ssh] keys[%d]: %w", path, i, err)
		}
		p.SSH = append(p.SSH, ref)
	}
	return p, nil
}

// ValidateRef checks that ref is a 1Password secret reference that is safe to
// put in an `op inject` template: it starts with op:// and holds no braces or
// line breaks.
func ValidateRef(ref string) error {
	if !strings.HasPrefix(ref, "op://") {
		return fmt.Errorf("ref %q must start with op://", ref)
	}
	if len(ref) > 512 {
		return fmt.Errorf("ref %.40q... is too long", ref)
	}
	if strings.ContainsAny(ref, "{}\r\n\x00") {
		return fmt.Errorf("ref %q must not contain braces or line breaks", ref)
	}
	if strings.Count(strings.TrimPrefix(ref, "op://"), "/") < 2 {
		return fmt.Errorf("ref %q must look like op://vault/item/field", ref)
	}
	return nil
}

// Machine is this machine's name for dev-<machine> vaults: $DOT_MACHINE if
// set, else the short hostname, lowercased.
func Machine() string {
	if m := os.Getenv("DOT_MACHINE"); m != "" {
		return strings.ToLower(m)
	}
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	h, _, _ = strings.Cut(h, ".")
	return strings.ToLower(h)
}

// ExpandMachine replaces {{machine}} (spaces inside the braces allowed) with m.
func ExpandMachine(ref, m string) string {
	return machineRE.ReplaceAllLiteralString(ref, m)
}

var machineRE = regexp.MustCompile(`\{\{\s*machine\s*\}\}`)

// DefaultRelayPort is used when dot.toml's [relay] addr has no port.
const DefaultRelayPort = "7419"

// DotToml is the private repo's dot.toml (only the parts dots sec and dots
// relay read).
type DotToml struct {
	Relay struct {
		Addr string `toml:"addr"`
	} `toml:"relay"`
}

// LoadDotToml reads <privateDir>/dot.toml. A missing file is not an error.
func LoadDotToml(privateDir string) (DotToml, error) {
	var d DotToml
	path := filepath.Join(privateDir, "dot.toml")
	_, err := toml.DecodeFile(path, &d)
	if errors.Is(err, fs.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, fmt.Errorf("%s: %w", path, err)
	}
	return d, nil
}

// RelayAddr returns [relay] addr as host:port (port defaulted), or "" when
// no relay is configured.
func (d DotToml) RelayAddr() string {
	a := strings.TrimSpace(d.Relay.Addr)
	if a == "" {
		return ""
	}
	if _, _, err := net.SplitHostPort(a); err == nil {
		return a
	}
	return net.JoinHostPort(strings.Trim(a, "[]"), DefaultRelayPort)
}

// RelayPort returns the port part of [relay] addr, or the default.
func (d DotToml) RelayPort() string {
	a := d.RelayAddr()
	if a == "" {
		return DefaultRelayPort
	}
	_, p, _ := net.SplitHostPort(a)
	return p
}
