package fetch

import (
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/run"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

func TestAllWritesStamp(t *testing.T) {
	runtest.FakeHome(t)
	remote := runtest.NewRemote(t)
	cfg := config.Defaults("acme")
	remote.Clone(t, cfg.PublicDir) // private not cloned: skipped
	remote.Commit(t, "a", "1")
	if _, ok := StampAge(); ok {
		t.Fatal("stamp exists before any fetch")
	}
	var errOut strings.Builder
	if err := All(cfg, &errOut); err != nil {
		t.Fatalf("All: %v %s", err, errOut.String())
	}
	if age, ok := StampAge(); !ok || age > 60e9 {
		t.Errorf("stamp age %v, %v", age, ok)
	}
	if n, _ := run.Behind(cfg.PublicDir); n != 1 {
		t.Errorf("behind %d after fetch, want 1", n)
	}
}
