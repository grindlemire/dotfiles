package check

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Term is one compiled denylist line.
type Term struct {
	Line    int    // line number in the denylist
	Pattern string // as written (POSIX extended regex)
	re      *regexp.Regexp
}

// Match reports whether s contains the term (case-insensitive).
func (t Term) Match(s string) bool { return t.re.MatchString(s) }

// LoadDenylist reads a denylist: one extended regex per line, matched
// case-insensitively; blank lines and lines starting with # (after optional
// spaces) are skipped, as hooks/pre-commit does. A line that doesn't compile
// is an error naming the line.
func LoadDenylist(path string) ([]Term, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseDenylist(data, path)
}

// ParseDenylist is LoadDenylist on bytes; name is used in errors.
func ParseDenylist(data []byte, name string) ([]Term, error) {
	var terms []Term
	var errs []string
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSuffix(sc.Text(), "\r")
		trimmed := strings.TrimLeft(line, " \t\v\f")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		re, err := CompileERE(line)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s:%d: %v", name, n, err))
			continue
		}
		terms = append(terms, Term{Line: n, Pattern: line, re: re})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return terms, fmt.Errorf("%s", strings.Join(errs, "\n"))
	}
	return terms, nil
}

// CompileERE compiles a POSIX extended regular expression, as `grep -iE`
// reads it, into a case-insensitive Go regexp.
func CompileERE(ere string) (*regexp.Regexp, error) {
	goRE, err := ConvertERE(ere)
	if err != nil {
		return nil, err
	}
	return regexp.Compile("(?i)" + goRE)
}

// ConvertERE rewrites the parts of POSIX ERE syntax that Go's regexp reads
// differently:
//
//   - in a bracket expression a backslash is literal, and a "]" right after
//     "[" or "[^" is literal;
//   - \< and \> (GNU) and [[:<:]] and [[:>:]] (BSD) are word boundaries;
//   - back-references (\1) have no Go equivalent and are an error.
//
// Everything else (classes like [[:alpha:]], \b, \w, \s, intervals) means the
// same in both.
func ConvertERE(ere string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(ere); i++ {
		c := ere[i]
		switch {
		case strings.HasPrefix(ere[i:], "[[:<:]]") || strings.HasPrefix(ere[i:], "[[:>:]]"):
			b.WriteString(`\b`)
			i += len("[[:<:]]") - 1
		case c == '[':
			end, class, err := convertBracket(ere, i)
			if err != nil {
				return "", err
			}
			b.WriteString(class)
			i = end
		case c == '\\':
			if i+1 >= len(ere) {
				return "", fmt.Errorf("trailing backslash in %q", ere)
			}
			next := ere[i+1]
			switch {
			case next == '<' || next == '>':
				b.WriteString(`\b`)
			case next >= '1' && next <= '9':
				return "", fmt.Errorf("back-reference \\%c in %q isn't supported", next, ere)
			default:
				b.WriteByte('\\')
				b.WriteByte(next)
			}
			i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

// convertBracket converts the bracket expression starting at ere[start] ("[")
// and returns the index of its closing "]" and the Go class.
func convertBracket(ere string, start int) (int, string, error) {
	var b strings.Builder
	b.WriteByte('[')
	i := start + 1
	if i < len(ere) && ere[i] == '^' {
		b.WriteByte('^')
		i++
	}
	if i < len(ere) && ere[i] == ']' {
		b.WriteString(`\]`)
		i++
	}
	for ; i < len(ere); i++ {
		c := ere[i]
		switch {
		case c == ']':
			b.WriteByte(']')
			return i, b.String(), nil
		case c == '[' && i+1 < len(ere) && (ere[i+1] == ':' || ere[i+1] == '.' || ere[i+1] == '='):
			delim := ere[i+1]
			end := strings.Index(ere[i+2:], string(delim)+"]")
			if end < 0 {
				return 0, "", fmt.Errorf("unterminated [%c in %q", delim, ere)
			}
			inner := ere[i+2 : i+2+end]
			switch delim {
			case ':':
				b.WriteString("[:" + inner + ":]")
			default:
				// collating element or equivalence class: the character itself
				b.WriteString(regexp.QuoteMeta(inner))
			}
			i += 2 + end + 1
		case c == '\\':
			b.WriteString(`\\`)
		case c == '[':
			b.WriteString(`\[`)
		default:
			b.WriteByte(c)
		}
	}
	return 0, "", fmt.Errorf("unterminated [ in %q", ere)
}

// leakHit is one denylist match.
type leakHit struct {
	File string
	Line int // 0 for a match on the path itself
	Term Term
	Text string
}

// leakCheck matches terms against the added lines and added paths of cs.
func leakCheck(terms []Term, cs *changeSet) []leakHit {
	var hits []leakHit
	for _, f := range cs.files {
		if f.added {
			for _, t := range terms {
				if t.Match(f.path) {
					hits = append(hits, leakHit{File: f.path, Term: t, Text: f.path})
					break
				}
			}
		}
		for _, l := range f.lines {
			for _, t := range terms {
				if t.Match(l.text) {
					hits = append(hits, leakHit{File: f.path, Line: l.n, Term: t, Text: l.text})
					break
				}
			}
		}
	}
	return hits
}

// truncate shortens s to n bytes (on a rune boundary), marking the cut.
func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }
