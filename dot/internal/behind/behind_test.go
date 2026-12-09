package behind

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

func TestReport(t *testing.T) {
	runtest.FakeHome(t)
	pub, priv := runtest.NewRemote(t), runtest.NewRemote(t)
	cfg := config.Defaults("acme")
	pub.Clone(t, cfg.PublicDir)
	priv.Clone(t, cfg.PrivateDir)

	report := func(quiet bool) string {
		var out strings.Builder
		Report(cfg, quiet, &out)
		return out.String()
	}
	if got := report(true); got != "" {
		t.Errorf("quiet, up to date: %q", got)
	}
	if got := report(false); got != "  Repos     ✓ up to date\n" {
		t.Errorf("not quiet, up to date: %q", got)
	}

	pub.Commit(t, "a", "1")
	pub.Commit(t, "b", "2")
	priv.Commit(t, "c", "3")
	if got := report(true); got != "" {
		t.Errorf("behind before a fetch should not show (no network): %q", got)
	}
	runtest.Git(t, cfg.PublicDir, "fetch", "--quiet")
	runtest.Git(t, cfg.PrivateDir, "fetch", "--quiet")
	want := "  Repos     ! dotfiles 2 commits behind, dotfiles-private 1 commit behind\n" +
		"              fix: dots update\n"
	if got := report(true); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestReportNotCloned(t *testing.T) {
	runtest.FakeHome(t)
	var out strings.Builder
	Report(config.Defaults("acme"), true, &out)
	if out.String() != "" {
		t.Errorf("got %q", out.String())
	}
}

func TestMaybeFetchFreshStamp(t *testing.T) {
	runtest.FakeHome(t)
	stamp := config.FetchStamp()
	runtest.Write(t, stamp, "x")
	old := time.Now().Add(-time.Hour)
	runtest.Must(t, os.Chtimes(stamp, old, old))
	MaybeFetch() // fresh: must not touch the stamp or start a fetch
	fi, err := os.Stat(stamp)
	if err != nil || !fi.ModTime().Equal(old) {
		t.Errorf("fresh stamp was rewritten (%v)", err)
	}
}
