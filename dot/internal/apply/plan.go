package apply

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/grindlemire/dotfiles/dot/internal/config"
	"github.com/grindlemire/dotfiles/dot/internal/fsx"
)

// Kind is how the safe-apply rule treats a target.
type Kind int

const (
	KindEntry  Kind = iota // a file, folder or symlink
	KindScript             // run_ script: always runs
	KindModify             // modify_ target: runs unless it is a foreign link or inside a skipped folder
)

// Step is one target the plan applies.
type Step struct {
	Target string
	Kind   Kind
	Next   byte // chezmoi's status second column
}

// Plan is what a safe apply of one source will do.
type Plan struct {
	Repo  config.Repo
	Steps []Step   // in chezmoi's order (before-scripts, entries, after-scripts)
	Skips []string // targets left alone, reported to the user
	// Reasons holds the skip line for a skipped target when it isn't the
	// usual SkipMessage (a modify_ target that is a link elsewhere, a target
	// dots adopt can take over, a dependent target).
	Reasons map[string]string
	// Why holds the Skip report for a skipped target when it isn't the
	// usual OwnFileSkip; it covers the same targets as Reasons.
	Why map[string]Skip
	// Hidden are targets skipped because a parent folder was skipped. They
	// aren't reported one by one.
	Hidden []string
	// Blocked maps a target skipped only because another target is skipped
	// (see dependents) to that other target.
	Blocked map[string]string
}

// dependents are targets that must not be written while another target of
// the same source is skipped, because writing them changes how the skipped
// one works. Paths are relative to $HOME.
var dependents = []struct {
	target, on string
	why        string // ends the skip line
}{
	// git config --global writes to ~/.gitconfig when it exists, and to
	// ~/.config/git/config only when it doesn't. An empty ~/.gitconfig next
	// to the user's own XDG config would send new settings there instead.
	{".gitconfig", ".config/git/config",
		"it would split git config --global writes away from the existing ~/.config/git/config"},
}

// Targets lists the targets to pass to chezmoi apply, in plan order: all of
// them, or only those of the given kinds.
func (p *Plan) Targets(kinds ...Kind) []string {
	var t []string
	for _, s := range p.Steps {
		if len(kinds) == 0 || slices.Contains(kinds, s.Kind) {
			t = append(t, s.Target)
		}
	}
	return t
}

// Counts returns how many entries change and how many scripts (and modify_
// targets) run.
func (p *Plan) Counts() (changes, scripts int) {
	for _, s := range p.Steps {
		if s.Kind == KindEntry {
			changes++
		} else {
			scripts++
		}
	}
	return
}

// SkipMessage is the one-line message for a skipped target, as dots status
// prints it; dots apply prints the Skip report instead.
func SkipMessage(target string) string {
	p := config.Collapse(target)
	return "skip: " + p + " exists and isn't managed by dots; move it aside or run dots apply --force " + p
}

// LinkSkipMessage is the message for a modify_ target that is a symlink to
// somewhere outside the repos: chezmoi would replace the link with a file.
func LinkSkipMessage(target, dest string) string {
	p := config.Collapse(target)
	return "skip: " + p + " is a link to " + config.Collapse(dest) +
		", outside the dotfiles; dots apply --force " + p + " would replace the link with a file"
}

// SkipLine is the one-line message for a skipped target.
func (p *Plan) SkipLine(target string) string {
	if r, ok := p.Reasons[target]; ok {
		return r
	}
	return SkipMessage(target)
}

// Skip is how dots apply reports a target it leaves alone: what is wrong in
// plain words, and the command that fixes it. Fix is empty for a target that
// only waits on another skipped target.
type Skip struct {
	Text string
	Fix  string
}

// SkipFor is the report for a skipped target.
func (p *Plan) SkipFor(target string) Skip {
	if s, ok := p.Why[target]; ok {
		return s
	}
	return OwnFileSkip(target)
}

// OwnFileSkip reports a target that is already there and isn't dots'.
func OwnFileSkip(target string) Skip {
	t := config.Collapse(target)
	return Skip{
		Text: t + " is already there and isn't from dots, so dots leaves it alone",
		Fix:  "dots apply --force " + t + " (replaces it; move it aside first to keep a copy)",
	}
}

// LinkSkip reports a modify_ target that is a link to somewhere outside the
// repos.
func LinkSkip(target, dest string) Skip {
	t := config.Collapse(target)
	return Skip{
		Text: t + " is a link to " + config.Collapse(dest) + ", outside the dotfiles, so dots leaves it alone",
		Fix:  "dots apply --force " + t + " (replaces the link with a file)",
	}
}

// AdoptSkip reports a target dots adopt can take over.
func AdoptSkip(target string) Skip {
	t := config.Collapse(target)
	return Skip{
		Text: t + " is already there and isn't from dots, so dots leaves it alone",
		Fix:  "dots adopt " + t + " (keeps its settings)",
	}
}

// DependentSkip reports a target held back while the one it depends on is
// skipped.
func DependentSkip(target, on, why string) Skip {
	return Skip{Text: config.Collapse(target) + " waits for " + config.Collapse(on) + ": " + why}
}

// planInput is what MakePlan decides from, so the decision can be tested
// without chezmoi.
type planInput struct {
	status  []StatusLine
	managed map[string]Managed
	written map[string]EntryState
	force   map[string]bool
	repos   fsx.Repos
	home    string
	// intended returns what a template target should contain, for the
	// "already has the intended content" rule; nil to skip that check.
	intended func(target string) ([]byte, bool)
}

// MakePlan reads chezmoi's view of the source and decides, target by
// target, what is safe to apply.
func MakePlan(c Chezmoi, repos fsx.Repos, force map[string]bool) (*Plan, error) {
	status, err := c.Status()
	if err != nil {
		return nil, err
	}
	p := &Plan{Repo: c.Repo}
	if len(status) == 0 {
		return p, nil
	}
	managed, err := c.Managed()
	if err != nil {
		return nil, err
	}
	written, err := c.Written()
	if err != nil {
		return nil, err
	}
	in := planInput{
		status: status, managed: managed, written: written, force: force,
		repos: repos, home: config.Home(),
		intended: func(target string) ([]byte, bool) {
			out, err := c.Runner().Output("chezmoi", c.Args("cat", target)...)
			if err != nil {
				return nil, false
			}
			return []byte(out), true
		},
	}
	decide(p, in)
	return p, nil
}

func decide(p *Plan, in planInput) {
	var skippedDirs []string
	under := func(t string) bool {
		for _, d := range skippedDirs {
			if strings.HasPrefix(t, d+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	skip := func(target, reason string, why Skip) {
		p.Skips = append(p.Skips, target)
		if reason != "" {
			if p.Reasons == nil {
				p.Reasons = map[string]string{}
				p.Why = map[string]Skip{}
			}
			p.Reasons[target] = reason
			p.Why[target] = why
		}
	}
	for _, st := range in.status {
		m := in.managed[st.Target]
		kind := kindOf(m.Source, st.Next)
		step := Step{Target: st.Target, Kind: kind, Next: st.Next}
		switch {
		case kind == KindScript:
			// Scripts write no target of their own: they always run.
			p.Steps = append(p.Steps, step)
		case in.force[st.Target]:
			p.Steps = append(p.Steps, step)
		case under(st.Target):
			// Everything beneath a skipped folder, modify_ targets included
			// (they would be written through a link the user owns).
			p.Hidden = append(p.Hidden, st.Target)
		case kind == KindModify:
			if dest, ok := foreignLink(st.Target, in.repos); ok {
				skip(st.Target, LinkSkipMessage(st.Target, dest), LinkSkip(st.Target, dest))
				continue
			}
			p.Steps = append(p.Steps, step)
		case safe(st, m, in):
			p.Steps = append(p.Steps, step)
		default:
			reason, why := "", Skip{}
			if _, ok := adoptableIn(in.home, st.Target); ok && IsRegular(st.Target) {
				reason, why = AdoptSkipMessage(st.Target), AdoptSkip(st.Target)
			}
			skip(st.Target, reason, why)
			skippedDirs = append(skippedDirs, st.Target)
		}
	}
	blockDependents(p, in.home, skip)
}

// blockDependents moves a dependent target from the steps to the skips when
// the target it depends on was skipped (or hidden in a skipped folder).
func blockDependents(p *Plan, home string, skip func(target, reason string, why Skip)) {
	skipped := map[string]bool{}
	for _, t := range p.Skips {
		skipped[t] = true
	}
	for _, t := range p.Hidden {
		skipped[t] = true
	}
	for _, d := range dependents {
		target, on := filepath.Join(home, d.target), filepath.Join(home, d.on)
		if !skipped[on] {
			continue
		}
		for i, s := range p.Steps {
			if s.Target != target {
				continue
			}
			p.Steps = append(p.Steps[:i], p.Steps[i+1:]...)
			skip(target, DependentSkipMessage(target, on, d.why), DependentSkip(target, on, d.why))
			if p.Blocked == nil {
				p.Blocked = map[string]string{}
			}
			p.Blocked[target] = on
			break
		}
	}
}

// DependentSkipMessage is the message for a target held back because the
// target it depends on is skipped.
func DependentSkipMessage(target, on, why string) string {
	return "skip: " + config.Collapse(target) + " isn't written while " + config.Collapse(on) + " is skipped: " + why
}

// foreignLink reports whether target is a symlink pointing outside both
// repos (existing or not), and where it points. chezmoi removes such a link
// before writing a modify_ target's output, which would cut it from the file
// it shares with something else.
func foreignLink(target string, repos fsx.Repos) (string, bool) {
	fi, err := os.Lstat(target)
	if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return "", false
	}
	dest, err := fsx.LinkDest(target)
	if err != nil {
		return "(unreadable)", true
	}
	if repos.Contains(dest) {
		return "", false
	}
	return dest, true
}

// unchangedSinceWritten reports whether target is still exactly what
// chezmoi's entry state says it last wrote there: a file with the recorded
// contents hash, or a symlink whose destination has the recorded hash.
// Having a record at all isn't enough: the record may be from another
// chezmoi source sharing the state, or the user may have changed the target
// since.
func unchangedSinceWritten(target string, es EntryState) bool {
	if es.ContentsSHA256 == "" {
		return false
	}
	fi, err := os.Lstat(target)
	if err != nil {
		return false
	}
	var data []byte
	switch {
	case es.Type == "file" && fi.Mode().IsRegular():
		if data, err = os.ReadFile(target); err != nil {
			return false
		}
	case es.Type == "symlink" && fi.Mode()&fs.ModeSymlink != 0:
		dest, err := os.Readlink(target)
		if err != nil {
			return false
		}
		data = []byte(dest)
	default:
		return false
	}
	sum := sha256.Sum256(data)
	return strings.EqualFold(hex.EncodeToString(sum[:]), es.ContentsSHA256)
}

func kindOf(source string, next byte) Kind {
	base := filepath.Base(source)
	switch {
	case next == 'R' || strings.HasPrefix(base, "run_"):
		return KindScript
	case strings.HasPrefix(base, "modify_"):
		return KindModify
	}
	return KindEntry
}

// safe applies the contract's rule to one entry.
func safe(st StatusLine, m Managed, in planInput) bool {
	state, err := in.repos.Inspect(st.Target)
	if err != nil {
		return false
	}
	switch state {
	case fsx.Missing, fsx.BrokenLink, fsx.RepoLink:
		return true
	}
	// Seen through a parent folder that is a link into a repo: repo content.
	if in.repos.UnderRepoLink(st.Target, in.home) {
		return true
	}
	// chezmoi wrote it and nobody changed it since.
	if es, ok := in.written[st.Target]; ok && st.Last == ' ' && unchangedSinceWritten(st.Target, es) {
		return true
	}
	srcBase := filepath.Base(m.Source)
	srcInfo, srcErr := os.Stat(m.Source)
	// An existing real folder where the source is a folder: chezmoi only
	// adjusts its permissions, unless the source is exact_ (which deletes
	// whatever the source doesn't list).
	if state == fsx.Dir && srcErr == nil && srcInfo.IsDir() {
		return !strings.HasPrefix(srcBase, "exact_") && !strings.Contains(srcBase, "_exact_")
	}
	// A real file that already has the intended content.
	if state == fsx.File && srcErr == nil && !srcInfo.IsDir() && st.Next == 'M' {
		have, err := os.ReadFile(st.Target)
		if err != nil {
			return false
		}
		if strings.HasPrefix(srcBase, "symlink_") {
			// A copy of the file the link will point to (chezmoi cat prints
			// the link's destination).
			if in.intended == nil {
				return false
			}
			dest, ok := in.intended(st.Target)
			if !ok {
				return false
			}
			d := strings.TrimSpace(string(dest))
			if d == "" {
				return false
			}
			if !filepath.IsAbs(d) {
				d = filepath.Join(filepath.Dir(st.Target), d)
			}
			want, err := os.ReadFile(d)
			return err == nil && bytes.Equal(have, want)
		}
		if strings.HasSuffix(srcBase, ".tmpl") {
			if in.intended == nil {
				return false
			}
			want, ok := in.intended(st.Target)
			return ok && bytes.Equal(bytes.TrimSpace(have), bytes.TrimSpace(want))
		}
		want, err := os.ReadFile(m.Source)
		return err == nil && bytes.Equal(have, want)
	}
	return false
}
