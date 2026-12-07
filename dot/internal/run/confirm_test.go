package run

import (
	"strings"
	"testing"
)

// TestConfirm: an empty line takes the default, but without a terminal, or
// without an answer, nobody said yes: Confirm says so and returns false even
// for a [Y/n] question.
func TestConfirm(t *testing.T) {
	oldTerm, oldIn, oldOut := StdinIsTerminal, confirmIn, confirmOut
	t.Cleanup(func() { StdinIsTerminal, confirmIn, confirmOut = oldTerm, oldIn, oldOut })
	for _, c := range []struct {
		name  string
		tty   bool
		input string
		def   bool
		want  bool
		said  string
	}{
		{"no terminal, default yes", false, "y\n", true, false, "Install x? [Y/n] no terminal to ask; skipping\n"},
		{"no terminal, default no", false, "", false, false, "Install x? [y/N] no terminal to ask; skipping\n"},
		{"no answer (EOF)", true, "", true, false, "Install x? [Y/n] \nno answer; skipping\n"},
		{"empty line takes the default", true, "\n", true, true, "Install x? [Y/n] "},
		{"empty line, default no", true, "\n", false, false, "Install x? [y/N] "},
		{"yes", true, "yes\n", false, true, "Install x? [y/N] "},
		{"y without a newline", true, "y", false, true, "Install x? [y/N] "},
		{"anything else is no", true, "sure\n", true, false, "Install x? [Y/n] "},
	} {
		var out strings.Builder
		StdinIsTerminal = func() bool { return c.tty }
		confirmIn, confirmOut = strings.NewReader(c.input), &out
		if got := Confirm("Install x?", c.def); got != c.want {
			t.Errorf("%s: Confirm = %t, want %t", c.name, got, c.want)
		}
		if out.String() != c.said {
			t.Errorf("%s: printed %q, want %q", c.name, out.String(), c.said)
		}
	}
}
