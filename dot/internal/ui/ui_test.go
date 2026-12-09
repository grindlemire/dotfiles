package ui

import (
	"bytes"
	"testing"
)

func TestLinesAndSummary(t *testing.T) {
	var b bytes.Buffer
	p := New(&b)
	p.Group("Tools")
	p.OK("mise installed")
	p.Warn("gh isn't installed")
	p.Fix("dots apply")
	p.Group("Git")
	p.OK("signing on")
	p.Summary("All good.")
	want := "" +
		"  Tools     ✓ mise installed\n" +
		"            ! gh isn't installed\n" +
		"              fix: dots apply\n" +
		"  Git       ✓ signing on\n" +
		"\n" +
		"  1 to look at, everything else ok\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}

func TestSummaryAllGood(t *testing.T) {
	var b bytes.Buffer
	p := New(&b)
	p.Group("Files")
	p.OK("nothing to change")
	p.Summary("Done.")
	if want := "  Files     ✓ nothing to change\n\n  Done.\n"; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
	b.Reset()
	New(&b).Summary("")
	if b.Len() != 0 {
		t.Errorf("empty done printed %q", b.String())
	}
}

func TestSummaryBroken(t *testing.T) {
	var b bytes.Buffer
	p := New(&b)
	p.Fail("x")
	p.Summary("Done.")
	if want := "            ✗ x\n\n  1 broken\n"; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
	p.Warn("y")
	b.Reset()
	p.Summary("Done.")
	if want := "\n  1 broken, 1 to look at\n"; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}

func TestSectionQuietAndVerbose(t *testing.T) {
	for _, tc := range []struct {
		name    string
		verbose bool
		add     func(s *Section)
		want    string
	}{
		{"all fine is one line", false, func(s *Section) { s.OK("a"); s.OK("b") },
			"  Setup     ✓ everything set up\n"},
		{"only problems show", false, func(s *Section) { s.OK("a"); s.Add(Warn, "b is off", "fix b") },
			"  Setup     ! b is off\n              fix: fix b\n"},
		{"verbose shows every check", true, func(s *Section) { s.OK("a"); s.Add(Fail, "b is broken") },
			"  Setup     ✓ a\n            ✗ b is broken\n"},
		{"empty prints nothing", false, func(s *Section) {}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b bytes.Buffer
			p := New(&b)
			p.Verbose = tc.verbose
			s := p.Section("Setup", "everything set up")
			tc.add(s)
			s.Done()
			if b.String() != tc.want {
				t.Errorf("got\n%q\nwant\n%q", b.String(), tc.want)
			}
		})
	}
}

func TestList(t *testing.T) {
	if got := List([]string{"a", "b", "c", "d"}, 2); got != "a, b and 2 more" {
		t.Errorf("got %q", got)
	}
	if got := List([]string{"a", "b"}, 2); got != "a, b" {
		t.Errorf("got %q", got)
	}
}
