// Package config loads dots' own config (~/.config/dots/config.toml) and
// knows the paths every command shares. See ../../CONTRACT.md.
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// Config is dots' per-machine config.
type Config struct {
	User          string // whose dotfiles: GitHub/GitStack owner
	Profile       string // "full" or "corp"
	PublicDir     string // public repo clone (absolute, ~ expanded)
	PrivateDir    string // private repo clone (absolute, ~ expanded)
	PublicRemote  string
	PrivateRemote string
}

// DefaultUser is used when no config exists and none is given on the command line.
const DefaultUser = "grindlemire"

// Defaults returns the config for user with nothing customized.
func Defaults(user string) Config {
	if user == "" {
		user = DefaultUser
	}
	return Config{
		User:          user,
		Profile:       "full",
		PublicDir:     Expand("~/dotfiles"),
		PrivateDir:    Expand("~/dotfiles-private"),
		PublicRemote:  "https://gitstack.sh/" + user + "/dotfiles.git",
		PrivateRemote: "https://gitstack.sh/" + user + "/dotfiles-private.git",
	}
}

// Path is where dots' config lives: $DOTS_CONFIG, else ~/.config/dots/config.toml.
func Path() string {
	if p := os.Getenv("DOTS_CONFIG"); p != "" {
		return Expand(p)
	}
	return filepath.Join(Home(), ".config", "dots", "config.toml")
}

// Load reads the config file, filling anything missing from the defaults. A
// missing file is not an error: it returns the defaults and exists=false.
func Load() (cfg Config, exists bool, err error) {
	f, err := os.Open(Path())
	if os.IsNotExist(err) {
		return Defaults(""), false, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	defer f.Close()

	vals := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return Config{}, true, fmt.Errorf("%s:%d: expected key = value", Path(), n)
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if i := strings.Index(v, " #"); i >= 0 && !strings.HasPrefix(v, `"`) {
			v = strings.TrimSpace(v[:i])
		}
		if uq, err := strconv.Unquote(v); err == nil {
			v = uq
		} else if strings.HasPrefix(v, `"`) {
			// a quoted value followed by a comment
			if end := strings.Index(v[1:], `"`); end >= 0 {
				v = v[1 : end+1]
			}
		}
		vals[k] = v
	}
	if err := sc.Err(); err != nil {
		return Config{}, true, err
	}

	cfg = Defaults(vals["user"])
	set := func(dst *string, key string, expand bool) {
		if v, ok := vals[key]; ok && v != "" {
			if expand {
				v = Expand(v)
			}
			*dst = v
		}
	}
	set(&cfg.Profile, "profile", false)
	set(&cfg.PublicDir, "public_dir", true)
	set(&cfg.PrivateDir, "private_dir", true)
	set(&cfg.PublicRemote, "public_remote", false)
	set(&cfg.PrivateRemote, "private_remote", false)
	if cfg.Profile != "full" && cfg.Profile != "corp" {
		return Config{}, true, fmt.Errorf("%s: profile must be full or corp, not %q", Path(), cfg.Profile)
	}
	return cfg, true, nil
}

// Save writes cfg to Path(), creating the folder.
func Save(cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(Path()), 0o755); err != nil {
		return err
	}
	body := fmt.Sprintf(`# Config for dots on this machine. See dot/CONTRACT.md in the dotfiles repo.
user = %q
profile = %q
public_dir = %q
private_dir = %q
public_remote = %q
private_remote = %q
`, cfg.User, cfg.Profile, Collapse(cfg.PublicDir), Collapse(cfg.PrivateDir), cfg.PublicRemote, cfg.PrivateRemote)
	return os.WriteFile(Path(), []byte(body), 0o644)
}

// Home is the user's home folder ($HOME).
func Home() string {
	if h := os.Getenv("HOME"); h != "" {
		return h
	}
	h, _ := os.UserHomeDir()
	return h
}

// Expand replaces a leading ~ with $HOME.
func Expand(p string) string {
	if p == "~" {
		return Home()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(Home(), p[2:])
	}
	return p
}

// Collapse replaces a leading $HOME with ~, for writing paths back.
func Collapse(p string) string {
	h := Home()
	if p == h {
		return "~"
	}
	if strings.HasPrefix(p, h+string(filepath.Separator)) {
		return "~/" + p[len(h)+1:]
	}
	return p
}

// PublicChezmoiConfig and the others are the chezmoi paths from the contract.
func PublicChezmoiConfig() string {
	return filepath.Join(Home(), ".config", "chezmoi", "chezmoi.toml")
}

// PublicChezmoiState is chezmoi's default state file next to the public
// config, which the public source uses.
func PublicChezmoiState() string {
	return filepath.Join(filepath.Dir(PublicChezmoiConfig()), "chezmoistate.boltdb")
}

// DefaultChezmoiSource is the source chezmoi uses when its config names
// none: $XDG_DATA_HOME/chezmoi, else ~/.local/share/chezmoi.
func DefaultChezmoiSource() string {
	if x := os.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "chezmoi")
	}
	return filepath.Join(Home(), ".local", "share", "chezmoi")
}

// ChezmoiSourceDir reads the top-level sourceDir setting from a chezmoi TOML
// config (keys compare case-insensitively, as chezmoi's do; a leading ~ is
// expanded). set is false when the file doesn't name one.
func ChezmoiSourceDir(path string) (dir string, set bool, err error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			break // top-level keys come before the first table
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.Trim(strings.TrimSpace(k), `"'`)
		if !strings.EqualFold(k, "sourceDir") && !strings.EqualFold(k, "source_dir") {
			continue
		}
		v = strings.TrimSpace(v)
		switch {
		case strings.HasPrefix(v, `"`):
			end := strings.Index(v[1:], `"`)
			if uq, err := strconv.Unquote(v[:end+2]); end >= 0 && err == nil {
				v = uq
			} else {
				return "", false, fmt.Errorf("%s: can't read sourceDir", path)
			}
		case strings.HasPrefix(v, "'"):
			end := strings.Index(v[1:], "'")
			if end < 0 {
				return "", false, fmt.Errorf("%s: can't read sourceDir", path)
			}
			v = v[1 : end+1]
		default:
			return "", false, fmt.Errorf("%s: can't read sourceDir", path)
		}
		return Expand(v), true, nil
	}
	return "", false, nil
}

func PrivateChezmoiConfig() string {
	return filepath.Join(Home(), ".config", "chezmoi-private", "chezmoi.toml")
}

func PrivateChezmoiState() string {
	return filepath.Join(Home(), ".config", "chezmoi-private", "chezmoistate.boltdb")
}

// RuntimeDir is a private, per-login folder for session caches and sockets:
// $XDG_RUNTIME_DIR/dots on Linux (memory-backed), $TMPDIR/dots-<uid> on macOS.
// It is created with mode 0700.
func RuntimeDir() (string, error) {
	var dir string
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" && runtime.GOOS == "linux" {
		dir = filepath.Join(x, "dots")
	} else {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("dots-%d", os.Getuid()))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

// CacheDir is ~/.cache/dots (or $XDG_CACHE_HOME/dots).
func CacheDir() string {
	if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		return filepath.Join(x, "dots")
	}
	return filepath.Join(Home(), ".cache", "dots")
}

// Repo is one of the two repo clones and the chezmoi paths that go with it.
type Repo struct {
	Name          string // "dotfiles" or "dotfiles-private", used in messages
	Dir           string // the clone (absolute; may be a symlink)
	Remote        string
	Private       bool
	ChezmoiConfig string
	ChezmoiState  string // empty for the public source: chezmoi's default
}

// PublicRepo and PrivateRepo describe the two clones.
func (c Config) PublicRepo() Repo {
	return Repo{Name: "dotfiles", Dir: c.PublicDir, Remote: c.PublicRemote, ChezmoiConfig: PublicChezmoiConfig()}
}

func (c Config) PrivateRepo() Repo {
	return Repo{Name: "dotfiles-private", Dir: c.PrivateDir, Remote: c.PrivateRemote, Private: true,
		ChezmoiConfig: PrivateChezmoiConfig(), ChezmoiState: PrivateChezmoiState()}
}

// Repos lists the repos this machine uses, public first. The corp profile
// never uses the private repo. Repos are listed whether or not they are cloned.
func (c Config) Repos() []Repo {
	if c.Profile == "corp" {
		return []Repo{c.PublicRepo()}
	}
	return []Repo{c.PublicRepo(), c.PrivateRepo()}
}

// RepoDirs is every path that counts as "inside a repo clone" for safe
// linking: both clone paths as configured (corp machines only ever have the
// public one, but a link into either is still dots').
func (c Config) RepoDirs() []string {
	return []string{c.PublicDir, c.PrivateDir}
}

// FetchStamp is the file `dots fetch` touches after fetching: ~/.cache/dots/fetched.
func FetchStamp() string {
	return filepath.Join(CacheDir(), "fetched")
}
