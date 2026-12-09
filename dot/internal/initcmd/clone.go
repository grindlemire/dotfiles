package initcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
	"github.com/grindlemire/dotfiles/dot/internal/update"
)

// noPrompt keeps git from asking for a username or password on the terminal.
var noPrompt = []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"}

// existing handles a clone that is already there: fetch it (not under
// --dry-run), then fast-forward it when it is clean and on its default
// branch, so init applies current files rather than stale ones. It prints
// the repo's line in the Repos group. It returns false when dir doesn't
// exist; an error when something that isn't a clone is in the way.
func existing(o *options, name, dir string) (bool, error) {
	if run.IsRepo(dir) {
		repo := config.Repo{Name: name, Dir: dir}
		var r update.Pulled
		g := run.Runner{Dir: dir, Env: noPrompt}
		if o.dryRun {
			r = update.FastForward(repo, true)
		} else if _, err := g.Output("git", "fetch", "--quiet"); err != nil {
			r = update.Pulled{Name: name, Mark: ui.Warn, Text: "couldn't fetch " + name + ", so it stays as it is",
				Fix: "dots update (once the network is back)", Detail: err.Error()}
		} else {
			r = update.FastForward(repo, false)
		}
		update.PrintRepos(o.out(), []update.Pulled{r}, o.dryRun)
		return true, nil
	}
	entries, err := os.ReadDir(dir)
	switch {
	case os.IsNotExist(err):
		if _, lerr := os.Lstat(dir); lerr == nil {
			return false, fmt.Errorf("%s is a broken link; move it aside", config.Collapse(dir))
		}
		return false, nil
	case err != nil:
		return false, fmt.Errorf("%s exists and isn't a git clone; move it aside: %v", config.Collapse(dir), err)
	case len(entries) > 0:
		return false, fmt.Errorf("%s exists and isn't a git clone; move it aside", config.Collapse(dir))
	}
	return false, nil // an empty folder: clone into it
}

// useRepoHooks points the clone's core.hooksPath at its hooks/ folder, so
// hooks/pre-commit (the leak check) runs on every commit there. A hooksPath
// that is already set is left alone.
func useRepoHooks(p *ui.Printer, name, dir string, dryRun bool) {
	if _, err := os.Stat(filepath.Join(dir, "hooks", "pre-commit")); err != nil {
		return
	}
	g := run.Runner{Dir: dir}
	if cur, _ := g.Output("git", "config", "--local", "--get", "core.hooksPath"); strings.TrimSpace(cur) != "" {
		return
	}
	if dryRun {
		p.Info("would turn on the leak check for commits in %s", name)
		return
	}
	if _, err := g.Output("git", "config", "--local", "core.hooksPath", "hooks"); err != nil {
		p.Warn("couldn't turn on the leak check for commits in %s", name)
		p.Detail("%v", err)
		p.Fix("git -C %s config core.hooksPath hooks", config.Collapse(dir))
		return
	}
	p.OK("turned on the leak check for commits in %s", name)
}

// clonePublic clones the public repo anonymously from public_remote, falling
// back to the GitHub URL. If the fallback is used, cfg.PublicRemote is left
// as configured (origin is the GitHub URL).
func clonePublic(o *options, cfg *config.Config) error {
	p := o.out()
	if ok, err := existing(o, "dotfiles", cfg.PublicDir); ok || err != nil {
		return err
	}
	urls := []string{cfg.PublicRemote}
	if gh := githubURL(cfg.User, "dotfiles"); gh != cfg.PublicRemote {
		urls = append(urls, gh)
	}
	dir := config.Collapse(cfg.PublicDir)
	if o.dryRun {
		p.Info("would clone dotfiles from %s into %s", urls[0], dir)
		if len(urls) > 1 {
			p.Detail("anonymously; if that fails, from %s", urls[1])
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(cfg.PublicDir), 0o755); err != nil {
		return err
	}
	var errs []string
	for _, u := range urls {
		_, err := run.Runner{Env: noPrompt}.Output("git", "-c", "credential.helper=", "clone", "--quiet", u, cfg.PublicDir)
		if err == nil {
			p.OK("cloned dotfiles from %s into %s", u, dir)
			return nil
		}
		errs = append(errs, fmt.Sprintf("%s: %v", u, err))
	}
	p.Fail("couldn't clone dotfiles")
	for _, e := range errs {
		p.Detail("%s", e)
	}
	p.Fix("dots init --public-remote <a URL that works>")
	return fmt.Errorf("couldn't clone the public repo")
}

// clonePrivate clones the private repo: first from private_remote with
// whatever git credentials exist, then from GitHub through gh (logging in by
// device code if needed and allowed). It returns whether the repo is there.
func clonePrivate(o *options, cfg config.Config) bool {
	p := o.out()
	dir := cfg.PrivateDir
	ok, err := existing(o, "dotfiles-private", dir)
	if err != nil {
		p.Warn("dotfiles-private isn't cloned: %v", err)
		return false
	}
	if ok {
		return true
	}
	gh := githubURL(cfg.User, "dotfiles-private")
	d := config.Collapse(dir)
	if o.dryRun {
		p.Info("would clone dotfiles-private from %s into %s", cfg.PrivateRemote, d)
		p.Detail("with this machine's git credentials; else from %s through gh", gh)
		return false
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		p.Warn("dotfiles-private isn't cloned: %v", err)
		return false
	}
	if _, err := (run.Runner{Env: noPrompt}).Output("git", "clone", "--quiet", cfg.PrivateRemote, dir); err == nil {
		p.OK("cloned dotfiles-private from %s into %s", cfg.PrivateRemote, d)
		return true
	}
	why := ""
	if ghPath, found := run.Look("gh"); !found {
		why = "gh isn't installed, so GitHub login isn't available either"
	} else {
		p.Info("no git credentials for %s here; trying GitHub through gh", cfg.PrivateRemote)
		if loggedIn, reason := ghLogin(o); !loggedIn {
			why = reason
		} else {
			helper := "!" + ghPath + " auth git-credential"
			_, err := run.Runner{Env: noPrompt}.Output("git", "-c", "credential.helper=", "-c", "credential.helper="+helper,
				"clone", "--quiet", gh, dir)
			if err == nil {
				p.OK("cloned dotfiles-private from %s into %s with gh's login", gh, d)
				setupGitHubRemote(p, dir, gh, cfg.PrivateRemote, helper)
				return true
			}
			why = fmt.Sprintf("cloning %s with gh failed: %v", gh, err)
		}
	}
	p.Warn("dotfiles-private isn't cloned, so init goes on without it")
	p.Detail("no git credentials for %s, and %s", cfg.PrivateRemote, why)
	p.Fix("gh auth login (or set up git credentials for %s), then dots init", cfg.PrivateRemote)
	return false
}

// ghLogin makes sure gh is logged in to github.com, offering a device-code
// login (approvable from another device) unless --yes. When it isn't, it
// says why.
func ghLogin(o *options) (bool, string) {
	if (run.Runner{}).Quiet("gh", "auth", "status", "--hostname", "github.com") {
		return true, ""
	}
	if o.yes {
		return false, "gh isn't logged in (--yes skips logins)"
	}
	if !run.Confirm(askLine("Log in to GitHub with gh? It shows a code you can approve from any device"), true) {
		return false, "gh isn't logged in"
	}
	if err := (run.Runner{}).Interactive("gh", "auth", "login", "--web", "--hostname", "github.com"); err != nil {
		return false, "gh auth login failed: " + err.Error()
	}
	if !(run.Runner{}).Quiet("gh", "auth", "status", "--hostname", "github.com") {
		return false, "gh still isn't logged in"
	}
	return true, ""
}

// setupGitHubRemote keeps the GitHub URL as remote "github" (which the
// branch keeps tracking, with gh as its credential helper) and points origin
// at private_remote.
func setupGitHubRemote(p *ui.Printer, dir, ghURL, remote, helper string) {
	if remote == ghURL {
		_, _ = run.Git(dir, "config", "--local", "--add", "credential.https://github.com.helper", "")
		_, _ = run.Git(dir, "config", "--local", "--add", "credential.https://github.com.helper", helper)
		return
	}
	steps := [][]string{
		{"remote", "rename", "origin", "github"},
		{"remote", "add", "origin", remote},
		{"config", "--local", "--add", "credential.https://github.com.helper", ""},
		{"config", "--local", "--add", "credential.https://github.com.helper", helper},
	}
	for _, s := range steps {
		if _, err := run.Git(dir, s...); err != nil {
			p.Warn("couldn't point dotfiles-private's origin at %s", remote)
			p.Detail("%v", err)
			p.Fix("%s", run.Format("git", append([]string{"-C", config.Collapse(dir)}, s...)...))
			return
		}
	}
	p.Detail("origin is %s; the branch tracks %s through gh", remote, ghURL)
}
