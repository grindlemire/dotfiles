package initcmd

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// ensureTools installs whichever of names is missing: brew on macOS (when
// brew exists), pacman on Arch (unless updates are pending; see archPlan),
// apt-get or dnf for git elsewhere, and otherwise the GitHub release binary
// for chezmoi and mise, checked against the release's checksums, into
// ~/.local/bin.
func ensureTools(o *options, names ...string) error {
	p := o.out()
	var missing []string
	for _, n := range names {
		if !run.Has(n) {
			missing = append(missing, n)
		}
	}
	if len(missing) == 0 {
		p.OK("%s installed", andList(names))
		return nil
	}
	switch {
	case runtime.GOOS == "darwin" && run.Has("brew"):
		cmd := append([]string{"brew", "install"}, missing...)
		line := run.Format(cmd[0], cmd[1:]...)
		if o.dryRun {
			p.Info("would install %s: %s", andList(missing), line)
			return nil
		}
		if !o.yes && !run.Confirm(askLine(fmt.Sprintf("Install %s with: %s?", andList(missing), line)), true) {
			return notInstalled(missing)
		}
		// brew asks nothing: its output is shown only when it fails.
		var out bytes.Buffer
		if err := (run.Runner{Out: &out, Err: &out}).Stream(cmd[0], cmd[1:]...); err != nil {
			p.Fail("couldn't install %s", andList(missing))
			for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
				p.Detail("%s", l)
			}
			p.Fix("%s", line)
			return errReported
		}
		p.OK("installed %s with brew", andList(missing))
		return nil
	case isArch():
		n := pacmanUpdates()
		pkgs, dl, err := archPlan(missing, n)
		if err != nil {
			return err
		}
		if len(pkgs) > 0 {
			return systemInstall(o, "pacman", []string{"-S", "--needed", "--noconfirm"}, pkgs)
		}
		p.Info("%d system updates are pending, and installing on top of them would be a partial upgrade, so %s come from their releases instead", n, andList(dl))
		p.Detail("sudo pacman -Syu installs the updates")
		missing = dl
	}
	var rest []string
	for _, n := range missing {
		if n != "git" {
			rest = append(rest, n)
			continue
		}
		switch {
		case run.Has("apt-get"):
			if err := systemInstall(o, "apt-get", []string{"install", "-y"}, []string{"git"}); err != nil {
				return err
			}
		case run.Has("dnf"):
			if err := systemInstall(o, "dnf", []string{"install", "-y"}, []string{"git"}); err != nil {
				return err
			}
		default:
			return fmt.Errorf("git isn't installed and dots doesn't know this system's package manager; install git and run dots init again")
		}
	}
	for _, n := range rest {
		if o.dryRun {
			p.Info("would download %s's latest release into ~/.local/bin (checksum verified)", n)
			continue
		}
		if err := downloadRelease(p, n); err != nil {
			return fmt.Errorf("installing %s: %w", n, err)
		}
	}
	return nil
}

// andList joins names as "a, b and c".
func andList(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// systemInstall runs a package manager through sudo (unless root), asking
// first unless --yes (so the package manager itself is told not to ask).
func systemInstall(o *options, pm string, args, pkgs []string) error {
	cmd := append(append([]string{pm}, args...), pkgs...)
	if os.Geteuid() != 0 {
		if !run.Has("sudo") {
			return fmt.Errorf("need to install %s but sudo isn't available; run as root: %s", strings.Join(pkgs, ", "), run.Format(cmd[0], cmd[1:]...))
		}
		cmd = append([]string{"sudo"}, cmd...)
	}
	line := run.Format(cmd[0], cmd[1:]...)
	if o.dryRun {
		o.out().Info("would install %s: %s", andList(pkgs), line)
		return nil
	}
	if !o.yes && !run.Confirm(askLine(fmt.Sprintf("Install %s with: %s?", andList(pkgs), line)), true) {
		return notInstalled(pkgs)
	}
	if pm == "apt-get" {
		update := []string{"apt-get", "update"}
		if os.Geteuid() != 0 {
			update = append([]string{"sudo"}, update...)
		}
		_ = run.Runner{}.Interactive(update[0], update[1:]...)
	}
	// Through sudo, which may ask for a password: attached to the terminal.
	if err := (run.Runner{}).Interactive(cmd[0], cmd[1:]...); err != nil {
		return err
	}
	o.out().OK("installed %s with %s", andList(pkgs), pm)
	return nil
}

// notInstalled is the error when the user (or the lack of a terminal to
// ask on) said no to installing tools.
func notInstalled(tools []string) error {
	return fmt.Errorf("%s not installed; install it and run dots init again (dots init --yes installs without asking)", strings.Join(tools, ", "))
}

// archPlan splits the missing tools on Arch into those to install with
// pacman and those to download. With updates pending, pacman -S would be a
// partial upgrade (as home/'s 10-packages script also avoids), so nothing
// goes through pacman: chezmoi and mise come from their releases, and git,
// which has none, waits for the upgrade.
func archPlan(missing []string, updates int) (pacman, download []string, err error) {
	if updates == 0 {
		return missing, nil, nil
	}
	for _, n := range missing {
		if n == "git" {
			return nil, nil, fmt.Errorf("git isn't installed and %d pacman updates are pending; installing now would be a partial upgrade, so run 'sudo pacman -Syu', then dots init again", updates)
		}
	}
	return nil, missing, nil
}

// pacmanUpdates counts the updates pacman knows are pending (pacman -Qu,
// against the last sync; it exits 1 when there are none).
func pacmanUpdates() int {
	out, _ := run.Runner{Timeout: 30 * time.Second}.Raw("pacman", "-Qu")
	return countLines(out)
}

func countLines(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			n++
		}
	}
	return n
}

// isArch reports whether this is Arch Linux (Omarchy included).
func isArch() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if _, err := os.Stat("/etc/arch-release"); err == nil {
		return true
	}
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(data), "\n") {
		if l == "ID=arch" || l == `ID="arch"` || strings.HasPrefix(l, "ID_LIKE=") && strings.Contains(l, "arch") {
			return true
		}
	}
	return false
}

// release describes where a tool's binary and checksums live.
type release struct {
	repo    string                                         // owner/name on GitHub
	asset   func(tag, goos, goarch string) string          // the file to download
	sums    func(tag string) string                        // the checksums file
	extract func(data []byte, tool string) ([]byte, error) // nil: the asset is the binary
}

var releases = map[string]release{
	"chezmoi": {
		repo: "twpayne/chezmoi",
		asset: func(tag, goos, goarch string) string {
			return fmt.Sprintf("chezmoi_%s_%s_%s.tar.gz", strings.TrimPrefix(tag, "v"), goos, goarch)
		},
		sums:    func(tag string) string { return fmt.Sprintf("chezmoi_%s_checksums.txt", strings.TrimPrefix(tag, "v")) },
		extract: untarFile,
	},
	"mise": {
		repo: "jdx/mise",
		asset: func(tag, goos, goarch string) string {
			if goos == "darwin" {
				goos = "macos"
			}
			if goarch == "amd64" {
				goarch = "x64"
			}
			return fmt.Sprintf("mise-%s-%s-%s", tag, goos, goarch)
		},
		sums: func(string) string { return "SHASUMS256.txt" },
	},
}

// httpClient gives up on a server that doesn't answer, but not on a slow
// download (the mise binary is tens of MB).
var httpClient = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	TLSHandshakeTimeout:   30 * time.Second,
	ResponseHeaderTimeout: 60 * time.Second,
}}

// downloadRelease puts the latest release binary of tool in ~/.local/bin.
func downloadRelease(p *ui.Printer, tool string) error {
	bin := filepath.Join(config.Home(), ".local", "bin")
	if _, err := os.Lstat(filepath.Join(bin, tool)); err == nil {
		return fmt.Errorf("%s exists but isn't an executable program; move it aside", config.Collapse(filepath.Join(bin, tool)))
	}
	dst, err := installRelease(tool, bin)
	if err != nil {
		return err
	}
	p.OK("installed %s's latest release as %s (checksum verified)", tool, config.Collapse(dst))
	if !onPath(bin) {
		p.Detail("%s isn't on PATH yet; the shell config adds it", config.Collapse(bin))
	}
	return nil
}

// installRelease downloads the latest release binary of tool, checks it
// against the release's checksums and writes it to dir/tool, returning that
// path. It writes nothing outside dir.
func installRelease(tool, dir string) (string, error) {
	rel, ok := releases[tool]
	if !ok {
		return "", fmt.Errorf("no release download known for %s", tool)
	}
	tag, err := latestTag(rel.repo)
	if err != nil {
		return "", err
	}
	asset := rel.asset(tag, runtime.GOOS, runtime.GOARCH)
	base := "https://github.com/" + rel.repo + "/releases/download/" + tag + "/"
	sums, err := get(base + rel.sums(tag))
	if err != nil {
		return "", err
	}
	data, err := get(base + asset)
	if err != nil {
		return "", err
	}
	if err := verifySum(sums, asset, data); err != nil {
		return "", err
	}
	if rel.extract != nil {
		if data, err = rel.extract(data, tool); err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "."+tool+"-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, tool)
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return "", err
	}
	return dst, nil
}

func onPath(dir string) bool {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.Clean(p) == dir {
			return true
		}
	}
	return false
}

// latestTag asks GitHub for the latest release's tag, from the redirect of
// /releases/latest (no API rate limit).
func latestTag(repo string) (string, error) {
	c := *httpClient
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Get("https://github.com/" + repo + "/releases/latest")
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	return tagFromLocation(resp.Header.Get("Location"))
}

func tagFromLocation(loc string) (string, error) {
	i := strings.LastIndex(loc, "/releases/tag/")
	if i < 0 {
		return "", fmt.Errorf("couldn't find the latest release (redirect to %q)", loc)
	}
	tag := path.Base(loc[i:])
	if tag == "" || tag == "tag" {
		return "", fmt.Errorf("couldn't find the latest release (redirect to %q)", loc)
	}
	return tag, nil
}

func get(url string) ([]byte, error) {
	resp, err := httpClient.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(resp.Body)
}

// verifySum checks data against asset's line in a sha256sum-style file
// ("<hex>  <name>", name possibly prefixed with "./" or "*").
func verifySum(sums []byte, asset string, data []byte) error {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 2 {
			continue
		}
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name != asset {
			continue
		}
		got := sha256.Sum256(data)
		if !strings.EqualFold(hex.EncodeToString(got[:]), fields[0]) {
			return fmt.Errorf("checksum mismatch for %s: refusing to install it", asset)
		}
		return nil
	}
	return fmt.Errorf("%s isn't listed in the release's checksums; refusing to install it", asset)
}

// untarFile returns the file named tool at the top of a .tar.gz.
func untarFile(data []byte, tool string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s not found in the archive", tool)
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && path.Clean(h.Name) == tool {
			return io.ReadAll(io.LimitReader(tr, 512<<20))
		}
	}
}
