package initcmd

import (
	"io"
	"os"
	"path/filepath"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// fetchChezmoi puts chezmoi's latest release binary in dir and returns its
// path. Tests replace it.
var fetchChezmoi = func(dir string) (string, error) { return installRelease("chezmoi", dir) }

// tempChezmoi lets a dry run on a machine without chezmoi still show the
// plan: when a repo is cloned, it fetches chezmoi into a temporary folder and
// points DOT_CHEZMOI at it. The returned func undoes that and removes the
// folder. If the fetch fails, it says why and the plan step says that
// installing chezmoi comes first.
func tempChezmoi(p *ui.Printer, repos []config.Repo) (cleanup func()) {
	cleanup = func() {}
	if run.Has("chezmoi") {
		return cleanup
	}
	cloned := false
	for _, r := range repos {
		cloned = cloned || run.IsRepo(r.Dir)
	}
	if !cloned {
		return cleanup
	}
	failed := func(err error) {
		p.Info("chezmoi isn't installed, and fetching it for the dry run failed")
		p.Detail("%v", err)
	}
	tmp, err := os.MkdirTemp("", "dots-chezmoi-")
	if err != nil {
		failed(err)
		return cleanup
	}
	bin, err := fetchChezmoi(tmp)
	if err != nil {
		os.RemoveAll(tmp) // made by us just now
		failed(err)
		return cleanup
	}
	old, had := os.LookupEnv("DOT_CHEZMOI")
	os.Setenv("DOT_CHEZMOI", bin)
	p.Info("fetched chezmoi into a temporary folder for this dry run, to show the plan; it is removed afterwards")
	return func() {
		if had {
			os.Setenv("DOT_CHEZMOI", old)
		} else {
			os.Unsetenv("DOT_CHEZMOI")
		}
		os.RemoveAll(tmp) // made by us
	}
}

// dryRunCopies points repo's chezmoi config and state at tmp, copying the
// existing files there first when keep is set, so a dry run's chezmoi init
// keeps the answers already given and writes only to tmp.
func dryRunCopies(repo *config.Repo, tmp string, keep bool) error {
	state := repo.ChezmoiState
	if state == "" {
		state = config.PublicChezmoiState()
	}
	cfg, st := filepath.Join(tmp, "chezmoi.toml"), filepath.Join(tmp, "chezmoistate.boltdb")
	if keep {
		for _, c := range [][2]string{{repo.ChezmoiConfig, cfg}, {state, st}} {
			if err := copyFile(c[0], c[1]); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	repo.ChezmoiConfig, repo.ChezmoiState = cfg, st
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
