// Package ui is how every dots command prints: results grouped under short
// labels, one mark per line, and a fix under each problem.
//
//	Setup     ✓ config, tools, both repos clean and up to date
//	Tools     ! gh isn't installed
//	            fix: dots apply
//
//	1 to look at, everything else ok
//
// Color is used only on a terminal, and never with NO_COLOR set or
// TERM=dumb. The setup scripts print the same layout through the shell
// helper in home/.chezmoitemplates/ui.sh.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// Mark is what a line reports.
type Mark int

const (
	OK   Mark = iota // done, or fine
	Warn             // needs a look; dots still works
	Fail             // broken
	Info             // neutral: a skip, a note, nothing needed
	Ask              // a question (the scripts' prompts)
)

var symbols = [...]string{"✓", "!", "✗", "·", "?"}
var colors = [...]string{"32", "33", "31", "2", "36"} // green, yellow, red, dim, cyan

const labelWidth = 9 // "Packages" plus a space

// Printer writes grouped lines to one writer.
type Printer struct {
	w       io.Writer
	color   bool
	Verbose bool // Section.Done prints every line, not just the problems

	label string // the current group's label, until its first line prints
	warns int
	fails int
}

// New returns a Printer for w, with color when w is a terminal.
func New(w io.Writer) *Printer {
	return &Printer{w: w, color: colorFor(w)}
}

func colorFor(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func (p *Printer) paint(code, s string) string {
	if !p.color || s == "" {
		return s
	}
	return "\033[" + code + "m" + s + "\033[0m"
}

// Group starts a group: its label prints on the next line only.
func (p *Printer) Group(label string) { p.label = label }

// Line prints one marked line in the current group and counts problems.
func (p *Printer) Line(m Mark, format string, a ...any) {
	switch m {
	case Warn:
		p.warns++
	case Fail:
		p.fails++
	}
	label := fmt.Sprintf("%-*s", labelWidth, p.label)
	if p.label != "" {
		label = p.paint("1", label)
	}
	p.label = ""
	fmt.Fprintf(p.w, "  %s %s %s\n", label, p.paint(colors[m], symbols[m]), fmt.Sprintf(format, a...))
}

func (p *Printer) OK(format string, a ...any)   { p.Line(OK, format, a...) }
func (p *Printer) Warn(format string, a ...any) { p.Line(Warn, format, a...) }
func (p *Printer) Fail(format string, a ...any) { p.Line(Fail, format, a...) }
func (p *Printer) Info(format string, a ...any) { p.Line(Info, format, a...) }

// Fix prints the command that fixes the line above, under its text.
func (p *Printer) Fix(format string, a ...any) {
	p.Detail("%s %s", p.paint("2", "fix:"), fmt.Sprintf(format, a...))
}

// Detail prints an unmarked line under the text of the line above.
func (p *Printer) Detail(format string, a ...any) {
	fmt.Fprintf(p.w, "  %*s   %s\n", labelWidth, "", fmt.Sprintf(format, a...))
}

// Blank prints an empty line.
func (p *Printer) Blank() { fmt.Fprintln(p.w) }

// Problems returns how many Warn and Fail lines have printed.
func (p *Printer) Problems() (warns, fails int) { return p.warns, p.fails }

// Summary ends the output: a blank line, then done when nothing needs a
// look, else the count of problems. Empty done prints nothing when all is
// well.
func (p *Printer) Summary(done string) {
	n := p.warns + p.fails
	switch {
	case n == 0 && done == "":
		return
	case n == 0:
		p.Blank()
		fmt.Fprintf(p.w, "  %s\n", done)
	case p.fails > 0:
		msg := fmt.Sprintf("%d broken", p.fails)
		if p.warns > 0 {
			msg += fmt.Sprintf(", %d to look at", p.warns)
		}
		p.Blank()
		fmt.Fprintf(p.w, "  %s\n", p.paint("31", msg))
	default:
		p.Blank()
		fmt.Fprintf(p.w, "  %s\n", p.paint("33", fmt.Sprintf("%d to look at, everything else ok", n)))
	}
}

// Section collects a group's checks and prints them in Done: one line when
// all are fine (unless Verbose), else only the problems.
type Section struct {
	p       *Printer
	label   string
	allGood string
	items   []item
}

type item struct {
	mark  Mark
	text  string
	fixes []string
}

// Section starts a collected group. allGood is its one line when every
// check in it is fine.
func (p *Printer) Section(label, allGood string) *Section {
	return &Section{p: p, label: label, allGood: allGood}
}

// Add records a check; fixes print under it, one per line.
func (s *Section) Add(m Mark, text string, fixes ...string) {
	s.items = append(s.items, item{m, text, fixes})
}

func (s *Section) OK(format string, a ...any) { s.Add(OK, fmt.Sprintf(format, a...)) }

// Done prints the section.
func (s *Section) Done() {
	if len(s.items) == 0 {
		return
	}
	problems := false
	for _, it := range s.items {
		if it.mark == Warn || it.mark == Fail {
			problems = true
		}
	}
	s.p.Group(s.label)
	if !problems && !s.p.Verbose {
		s.p.OK("%s", s.allGood)
		return
	}
	for _, it := range s.items {
		if !s.p.Verbose && (it.mark == OK || it.mark == Info) {
			continue
		}
		s.p.Line(it.mark, "%s", it.text)
		for _, f := range it.fixes {
			s.p.Fix("%s", f)
		}
	}
}

// List joins items for a line, naming at most max and counting the rest.
func List(items []string, max int) string {
	if len(items) <= max {
		return strings.Join(items, ", ")
	}
	return strings.Join(items[:max], ", ") + fmt.Sprintf(" and %d more", len(items)-max)
}
