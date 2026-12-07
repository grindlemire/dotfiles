package status

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
)

// TestPrintPlan: targets dots apply skips aren't listed as changes; they get
// their own section with the skip line, adopt hint included.
func TestPrintPlan(t *testing.T) {
	home := runtest.FakeHome(t)
	h := func(p string) string { return filepath.Join(home, p) }
	status := []apply.StatusLine{
		{Last: ' ', Next: 'A', Target: h(".zshrc")},
		{Last: ' ', Next: 'M', Target: h(".config/git/config")},
		{Last: ' ', Next: 'M', Target: h(".ssh/config")},
		{Last: ' ', Next: 'A', Target: h(".tool")},
		{Last: ' ', Next: 'A', Target: h(".tool/conf")},
		{Last: ' ', Next: 'R', Target: h("setup.sh")},
	}
	plan := &apply.Plan{
		Skips: []string{h(".config/git/config"), h(".ssh/config"), h(".tool")},
		Reasons: map[string]string{
			h(".config/git/config"): apply.AdoptSkipMessage(h(".config/git/config")),
			h(".ssh/config"):        apply.AdoptSkipMessage(h(".ssh/config")),
		},
		Hidden: []string{h(".tool/conf")},
	}
	var out strings.Builder
	printPlan(&out, "dotfiles", status, plan)
	want := `dotfiles chezmoi: dots apply would change (first column: changed since chezmoi wrote it; second: what apply does):
   A ~/.zshrc
   R ~/setup.sh
dotfiles chezmoi: dots apply skips:
  skip: ~/.config/git/config exists and isn't managed by dots; move it aside or run dots apply --force ~/.config/git/config; to keep its settings: dots adopt ~/.config/git/config
  skip: ~/.ssh/config exists and isn't managed by dots; move it aside or run dots apply --force ~/.ssh/config; to keep its settings: dots adopt ~/.ssh/config
  skip: ~/.tool exists and isn't managed by dots; move it aside or run dots apply --force ~/.tool
  also skipped: 1 target(s) inside the skipped folders above
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}

	out.Reset()
	printPlan(&out, "dotfiles", status[1:3], &apply.Plan{Skips: []string{h(".config/git/config"), h(".ssh/config")}})
	if !strings.HasPrefix(out.String(), "dotfiles chezmoi: nothing to apply\ndotfiles chezmoi: dots apply skips:\n") {
		t.Errorf("only skips:\n%s", out.String())
	}
}
