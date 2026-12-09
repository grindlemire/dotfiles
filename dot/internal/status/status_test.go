package status

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/grindlemire/dotfiles/dot/internal/apply"
	"github.com/grindlemire/dotfiles/dot/internal/run/runtest"
	"github.com/grindlemire/dotfiles/dot/internal/ui"
)

// TestPrintPlan: files and setup steps are counted and named; each target
// dots apply leaves alone gets its own line and the command that takes it
// over.
func TestPrintPlan(t *testing.T) {
	home := runtest.FakeHome(t)
	h := func(p string) string { return filepath.Join(home, p) }
	plan := &apply.Plan{
		Steps: []apply.Step{
			{Target: h(".zshrc"), Kind: apply.KindEntry},
			{Target: h(".claude/settings.json"), Kind: apply.KindModify},
			{Target: h("10-packages.sh"), Kind: apply.KindScript},
			{Target: h("20-mise.sh"), Kind: apply.KindScript},
			{Target: h("40-claude.sh"), Kind: apply.KindScript},
			{Target: h("60-acme-thing.sh"), Kind: apply.KindScript},
		},
		Skips: []string{h(".config/git/config"), h(".tool"), h(".gitconfig")},
		Reasons: map[string]string{
			h(".config/git/config"): apply.AdoptSkipMessage(h(".config/git/config")),
		},
		Blocked: map[string]string{h(".gitconfig"): h(".config/git/config")},
		Hidden:  []string{h(".tool/conf")},
	}
	var out strings.Builder
	p := ui.New(&out)
	p.Group("Public")
	printPlan(p, plan)
	want := `  Public    · 2 files change on the next dots apply: ~/.zshrc, ~/.claude/settings.json
            · 4 setup steps run on the next dots apply: packages, tools, Claude, acme thing
            ! ~/.config/git/config was here before dots, so dots leaves it alone
              fix: dots adopt ~/.config/git/config
            ! ~/.tool was here before dots, so dots leaves it alone
              fix: dots apply --force ~/.tool
              that replaces it; to keep it, move it aside first
            ! ~/.gitconfig waits until dots manages ~/.config/git/config
            · 1 file inside those left alone too
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}

	out.Reset()
	p = ui.New(&out)
	printPlan(p, &apply.Plan{})
	if want := "            · nothing for dots apply to do\n"; out.String() != want {
		t.Errorf("empty plan: got %q, want %q", out.String(), want)
	}
}
