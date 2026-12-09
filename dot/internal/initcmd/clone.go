package initcmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/update"
)

// noPrompt keeps git from asking for a username or password on the terminal.
var noPrompt = []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"}

// existing handles a clone that is already there: fetch it (not under
// --dry-run), then fast-forward it when it is clean and on its default
// branch, so init applies current files rather than stale ones. It returns
// false when dir doesn't exist; an error when something that isn't a clone
// is in the way.
func existing(o *options, name, dir string) (bool, error) {
	if run.IsRepo(dir) {
		repo := config.Repo{Name: name, Dir: dir}
		if o.dryRun {
			fmt.Printf("%s: already cloned at %s\n", name, config.Collapse(dir))
			_ = update.FastForward(repo, true, os.Stdout)
			if n, ok := run.Behind(dir); ok && n > 0 {
				fmt.Printf("%s: (as of its last fetch; the plan below is for what is checked out now)\n", name)
			}
			return true, nil
		}
		g := run.Runner{Dir: dir, Env: noPrompt}
		if _, err := g.Output("git", "fetch", "--quiet"); err != nil {
			fmt.Printf("%s: already cloned at %s; fetch failed (left as is): %v\n", name, config.Collapse(dir), err)
			return true, nil
		}
		fmt.Printf("%s: already cloned at %s; fetched\n", name, config.Collapse(dir))
		if err := update.FastForward(repo, false, os.Stdout); err != nil {
			fmt.Printf("%s: %v\n", name, err)
		}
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
func useRepoHooks(name, dir string, dryRun bool) {
	if _, err := os.Stat(filepath.Join(dir, "hooks", "pre-commit")); err != nil {
		return
	}
	g := run.Runner{Dir: dir}
	if cur, _ := g.Output("git", "config", "--local", "--get", "core.hooksPath"); strings.TrimSpace(cur) != "" {
		return
	}
	if dryRun {
		fmt.Printf("%s: would set core.hooksPath=hooks, so commits run its leak check\n", name)
		return
	}
	if _, err := g.Output("git", "config", "--local", "core.hooksPath", "hooks"); err != nil {
		fmt.Printf("%s: couldn't set core.hooksPath (commits skip its leak check): %v\n", name, err)
		return
	}
	fmt.Printf("%s: core.hooksPath=hooks, so commits run its leak check\n", name)
}

// clonePublic clones the public repo anonymously from public_remote, falling
// back to the GitHub URL. If the fallback is used, cfg.PublicRemote is left
// as configured (origin is the GitHub URL).
func clonePublic(o *options, cfg *config.Config) error {
	if ok, err := existing(o, "dotfiles", cfg.PublicDir); ok || err != nil {
		return err
	}
	urls := []string{cfg.PublicRemote}
	if gh := githubURL(cfg.User, "dotfiles"); gh != cfg.PublicRemote {
		urls = append(urls, gh)
	}
	if o.dryRun {
		fmt.Printf("would clone %s into %s (anonymously; falling back to %s)\n", urls[0], config.Collapse(cfg.PublicDir), urls[len(urls)-1])
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(cfg.PublicDir), 0o755); err != nil {
		return err
	}
	var lastErr error
	for _, u := range urls {
		_, err := run.Runner{Env: noPrompt}.Output("git", "-c", "credential.helper=", "clone", "--quiet", u, cfg.PublicDir)
		if err == nil {
			fmt.Printf("cloned %s into %s\n", u, config.Collapse(cfg.PublicDir))
			return nil
		}
		fmt.Printf("couldn't clone %s anonymously: %v\n", u, err)
		lastErr = err
	}
	return fmt.Errorf("couldn't clone the public repo: %w", lastErr)
}

// clonePrivate clones the private repo: first from private_remote with
// whatever git credentials exist, then from GitHub through gh (logging in by
// device code if needed and allowed). It returns whether the repo is there.
func clonePrivate(o *options, cfg config.Config) bool {
	dir := cfg.PrivateDir
	ok, err := existing(o, "dotfiles-private", dir)
	if err != nil {
		fmt.Println("dotfiles-private:", err)
		return false
	}
	if ok {
		return true
	}
	gh := githubURL(cfg.User, "dotfiles-private")
	if o.dryRun {
		fmt.Printf("would clone %s into %s (existing git credentials; else %s through gh)\n", cfg.PrivateRemote, config.Collapse(dir), gh)
		return false
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		fmt.Println("dotfiles-private:", err)
		return false
	}
	if _, err := (run.Runner{Env: noPrompt}).Output("git", "clone", "--quiet", cfg.PrivateRemote, dir); err == nil {
		fmt.Printf("cloned %s into %s\n", cfg.PrivateRemote, config.Collapse(dir))
		return true
	}
	fmt.Printf("no git credentials for %s here\n", cfg.PrivateRemote)
	if ghPath, found := run.Look("gh"); found {
		if ghLogin(o) {
			helper := "!" + ghPath + " auth git-credential"
			_, err := run.Runner{Env: noPrompt}.Output("git", "-c", "credential.helper=", "-c", "credential.helper="+helper,
				"clone", "--quiet", gh, dir)
			if err == nil {
				fmt.Printf("cloned %s into %s with gh's credentials\n", gh, config.Collapse(dir))
				setupGitHubRemote(dir, gh, cfg.PrivateRemote, helper)
				return true
			}
			fmt.Printf("couldn't clone %s with gh: %v\n", gh, err)
		}
	} else {
		fmt.Println("gh isn't installed, so GitHub login isn't available")
	}
	fmt.Println("continuing without the private repo")
	fmt.Printf("to add it later: set up git credentials for %s, or run gh auth login; then run dots init again (it only fills in what's missing)\n", cfg.PrivateRemote)
	return false
}

// ghLogin makes sure gh is logged in to github.com, offering a device-code
// login (approvable from another device) unless --yes.
func ghLogin(o *options) bool {
	if (run.Runner{}).Quiet("gh", "auth", "status", "--hostname", "github.com") {
		return true
	}
	if o.yes {
		fmt.Println("gh isn't logged in, and --yes skips logins")
		return false
	}
	if !run.Confirm("Log in to GitHub with gh? It shows a code you can approve from any device", true) {
		return false
	}
	if err := (run.Runner{}).Interactive("gh", "auth", "login", "--web", "--hostname", "github.com"); err != nil {
		fmt.Println("gh auth login:", err)
		return false
	}
	return (run.Runner{}).Quiet("gh", "auth", "status", "--hostname", "github.com")
}

// setupGitHubRemote keeps the GitHub URL as remote "github" (which the
// branch keeps tracking, with gh as its credential helper) and points origin
// at private_remote.
func setupGitHubRemote(dir, ghURL, remote, helper string) {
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
			fmt.Printf("dotfiles-private: git %v: %v\n", s, err)
			return
		}
	}
	fmt.Printf("remotes: origin = %s, github = %s (the branch tracks github)\n", remote, ghURL)
}
