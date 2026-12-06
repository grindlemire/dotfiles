package run

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// UpToDateFast reports, without starting git, whether HEAD and its upstream
// point at the same commit. known is false when it can't tell from the files
// (detached HEAD, unusual config, missing refs): ask git then. It exists
// because `dots behind` runs at every shell start.
func UpToDateFast(dir string) (upToDate, known bool) {
	gitDir, commonDir, ok := gitDirs(dir)
	if !ok {
		return false, false
	}
	head, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return false, false
	}
	ref, ok := strings.CutPrefix(strings.TrimSpace(string(head)), "ref: ")
	if !ok {
		return false, false
	}
	branch, ok := strings.CutPrefix(ref, "refs/heads/")
	if !ok {
		return false, false
	}
	remote, merge := upstreamOf(filepath.Join(commonDir, "config"), branch)
	mergeBranch, ok := strings.CutPrefix(merge, "refs/heads/")
	if remote == "" || remote == "." || !ok {
		return false, false
	}
	local := readRef(commonDir, ref)
	up := readRef(commonDir, "refs/remotes/"+remote+"/"+mergeBranch)
	if local == "" || up == "" {
		return false, false
	}
	return local == up, local == up
}

// gitDirs finds the git dir (per worktree) and the common dir (shared refs
// and config) for a clone or worktree at dir.
func gitDirs(dir string) (gitDir, commonDir string, ok bool) {
	dotGit := filepath.Join(dir, ".git")
	fi, err := os.Stat(dotGit)
	if err != nil {
		return "", "", false
	}
	gitDir = dotGit
	if !fi.IsDir() {
		data, err := os.ReadFile(dotGit)
		if err != nil {
			return "", "", false
		}
		p, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if !ok {
			return "", "", false
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		gitDir = p
	}
	commonDir = gitDir
	if data, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		p := strings.TrimSpace(string(data))
		if !filepath.IsAbs(p) {
			p = filepath.Join(gitDir, p)
		}
		commonDir = p
	}
	return gitDir, commonDir, true
}

// upstreamOf reads branch.<b>.remote and branch.<b>.merge from a git config
// file (no includes; good enough for a fast path that falls back to git).
func upstreamOf(configPath, branch string) (remote, merge string) {
	f, err := os.Open(configPath)
	if err != nil {
		return "", ""
	}
	defer f.Close()
	want := `[branch "` + branch + `"]`
	in := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			in = line == want
			continue
		}
		if !in {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "remote":
			remote = strings.TrimSpace(v)
		case "merge":
			merge = strings.TrimSpace(v)
		}
	}
	return remote, merge
}

// readRef resolves a ref to a commit id from a loose ref file or packed-refs.
func readRef(commonDir, ref string) string {
	if data, err := os.ReadFile(filepath.Join(commonDir, filepath.FromSlash(ref))); err == nil {
		s := strings.TrimSpace(string(data))
		if strings.HasPrefix(s, "ref: ") {
			return ""
		}
		return s
	}
	f, err := os.Open(filepath.Join(commonDir, "packed-refs"))
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		id, name, ok := strings.Cut(sc.Text(), " ")
		if ok && name == ref {
			return id
		}
	}
	return ""
}
