package run

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
)

// gitStackTimeout is how long a gs gets to answer --version.
var gitStackTimeout = 5 * time.Second

var gitStackCache struct {
	sync.Mutex
	key  string
	path string
	ok   bool
}

// GitStack finds GitStack's gs. On Linux, gs is often Ghostscript, which
// started with arguments it doesn't know can sit in its interactive prompt,
// so every gs on PATH (then ~/.local/bin/gs) is asked `gs --version`, with
// stdin on /dev/null and a short timeout, and only one that answers "gs ..."
// counts (GitStack prints "gs version X"; Ghostscript a bare version). The
// answer is cached for the current PATH and HOME.
func GitStack() (string, bool) {
	key := os.Getenv("PATH") + "\x00" + config.Home()
	c := &gitStackCache
	c.Lock()
	defer c.Unlock()
	if c.key == key {
		return c.path, c.ok
	}
	c.key, c.path, c.ok = key, "", false
	for _, p := range gsCandidates() {
		if isGitStack(p) {
			c.path, c.ok = p, true
			break
		}
	}
	return c.path, c.ok
}

// gsCandidates lists the executable files named gs on PATH, in order, then
// ~/.local/bin/gs.
func gsCandidates() []string {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	dirs = append(dirs, filepath.Join(config.Home(), ".local", "bin"))
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		p := filepath.Join(d, "gs")
		if seen[p] {
			continue
		}
		seen[p] = true
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			out = append(out, p)
		}
	}
	return out
}

func isGitStack(p string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), gitStackTimeout)
	defer cancel()
	c := exec.CommandContext(ctx, p, "--version")
	c.Stdin = nil // the null device: never the terminal
	c.WaitDelay = time.Second
	out, err := c.Output()
	return err == nil && strings.HasPrefix(string(out), "gs ")
}
