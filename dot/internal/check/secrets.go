package check

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// AllowSecretMarker on a line suppresses secret findings on that line.
const AllowSecretMarker = "dots:allow-secret"

// secretRule is one built-in pattern. When value is set it is called with
// the submatches and decides whether the match is a real secret.
type secretRule struct {
	name  string
	re    *regexp.Regexp
	group int // submatch holding the secret (0: whole match)
	value func(v string) bool
}

var secretRules = []secretRule{
	{name: "private key block", re: regexp.MustCompile(`-----BEGIN[ A-Z0-9]*PRIVATE KEY( BLOCK)?-----`)},
	{name: "AWS access key ID", re: regexp.MustCompile(`\b((?:AKIA|ASIA|ABIA|ACCA)[0-9A-Z]{16})\b`), group: 1},
	{name: "AWS secret access key", re: regexp.MustCompile(`(?i)aws_?secret_?access_?key["']?\s*[:=]\s*["']?([A-Za-z0-9/+]{40})\b`), group: 1, value: highEntropy(4.0)},
	{name: "GitHub token", re: regexp.MustCompile(`\b((?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{36,})\b`), group: 1},
	{name: "GitHub fine-grained token", re: regexp.MustCompile(`\b(github_pat_[A-Za-z0-9_]{50,})\b`), group: 1},
	{name: "Slack token", re: regexp.MustCompile(`\b(xox[abprse]-[A-Za-z0-9-]{10,})`), group: 1, value: hasDigit},
	{name: "Slack webhook", re: regexp.MustCompile(`(https://hooks\.slack\.com/services/T[A-Z0-9]+/B[A-Z0-9]+/[A-Za-z0-9]+)`), group: 1},
	{name: "Anthropic API key", re: regexp.MustCompile(`\b(sk-ant-[A-Za-z0-9_-]{20,})`), group: 1, value: hasDigit},
	{name: "OpenAI API key", re: regexp.MustCompile(`\b(sk-(?:proj-|svcacct-|admin-)?[A-Za-z0-9_-]{32,})`), group: 1, value: notAnthropicAndRandom},
	{name: "Stripe key", re: regexp.MustCompile(`\b((?:sk|rk|pk)_(?:live|test)_[A-Za-z0-9]{16,})\b`), group: 1, value: hasDigit},
	{name: "Stripe webhook secret", re: regexp.MustCompile(`\b(whsec_[A-Za-z0-9]{24,})\b`), group: 1, value: hasDigit},
	{name: "JWT", re: regexp.MustCompile(`\b(eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{16,})`), group: 1},
	{
		// password = "...", "apiKey": "...", TOKEN := '...'
		name: "secret assignment",
		re: regexp.MustCompile(`(?i)([a-z0-9_.-]*(?:password|passwd|passphrase|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|credential)[a-z0-9_.-]*)["']?\s*(?::=|=|:)\s*` +
			`["']([^"'\s]{8,})["']`),
		group: 2,
		value: looksRandom,
	},
}

func hasDigit(v string) bool { return strings.ContainsAny(v, "0123456789") }

func notAnthropicAndRandom(v string) bool {
	if strings.HasPrefix(v, "sk-ant-") {
		return false // the Anthropic rule reports it
	}
	return looksRandom(v)
}

func highEntropy(min float64) func(string) bool {
	return func(v string) bool { return entropy(v) >= min }
}

// looksRandom says whether v looks like a generated secret rather than a
// placeholder, a variable reference, a name or a path.
func looksRandom(v string) bool {
	lower := strings.ToLower(v)
	for _, s := range []string{"$", "{{", "}}", "%", "<", ">", "op://", "example", "xxxx", "changeme", "your", "redacted", "placeholder", "dummy", "secret", "password", "token"} {
		if strings.Contains(lower, s) {
			return false
		}
	}
	if strings.HasPrefix(v, "/") || strings.HasPrefix(v, "~") || strings.HasPrefix(v, ".") || strings.Contains(v, "://") {
		return false
	}
	classes := 0
	for _, set := range []string{"abcdefghijklmnopqrstuvwxyz", "ABCDEFGHIJKLMNOPQRSTUVWXYZ", "0123456789"} {
		if strings.ContainsAny(v, set) {
			classes++
		}
	}
	if !hasDigit(v) || classes < 2 {
		return false
	}
	return len(v) >= 12 && entropy(v) >= 3.5
}

// entropy is the Shannon entropy of s in bits per character.
func entropy(s string) float64 {
	if s == "" {
		return 0
	}
	counts := map[rune]int{}
	n := 0
	for _, r := range s {
		counts[r]++
		n++
	}
	var h float64
	for _, c := range counts {
		p := float64(c) / float64(n)
		h -= p * math.Log2(p)
	}
	return h
}

// secretHit is one secret finding. Match is already redacted.
type secretHit struct {
	File  string
	Line  int
	Rule  string
	Match string
}

// redact keeps a few leading characters of a secret so it can be found.
func redact(s string) string {
	keep := 4
	if strings.HasPrefix(s, "-----") {
		return s // a key block header holds no secret
	}
	for _, p := range []string{"sk-ant-", "github_pat_", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "xoxb-", "xoxp-", "sk_live_", "sk_test_", "rk_live_", "rk_test_", "whsec_", "eyJ", "sk-"} {
		if strings.HasPrefix(s, p) {
			keep = len(p) + 2
			break
		}
	}
	if keep > len(s)/2 {
		keep = len(s) / 2
	}
	return s[:keep] + strings.Repeat("*", 8)
}

// scanLine runs the built-in rules over one line.
func scanLine(text string) []secretHit {
	if strings.Contains(text, AllowSecretMarker) {
		return nil
	}
	var hits []secretHit
	for _, r := range secretRules {
		for _, m := range r.re.FindAllStringSubmatch(text, -1) {
			v := m[r.group]
			if r.value != nil && !r.value(v) {
				continue
			}
			hits = append(hits, secretHit{Rule: r.name, Match: redact(v)})
			break
		}
	}
	return hits
}

// builtinSecretScan scans the added lines of cs with the built-in rules.
func builtinSecretScan(cs *changeSet) []secretHit {
	var hits []secretHit
	for _, f := range cs.files {
		for _, l := range f.lines {
			for _, h := range scanLine(l.text) {
				h.File, h.Line = f.path, l.n
				hits = append(hits, h)
			}
		}
	}
	return hits
}

// gitleaksFinding is the part of gitleaks' JSON report we use.
type gitleaksFinding struct {
	RuleID      string `json:"RuleID"`
	Description string `json:"Description"`
	File        string `json:"File"`
	StartLine   int    `json:"StartLine"`
	Match       string `json:"Match"`
}

// gitleaksScan runs gitleaks over the same changes as cs. Findings on lines
// carrying the allow marker are dropped.
func gitleaksScan(bin, tmp string, cs *changeSet) ([]secretHit, error) {
	report := filepath.Join(tmp, "gitleaks.json")
	common := []string{"--report-format", "json", "--report-path", report, "--redact", "--no-banner", "--exit-code", "0", "--log-level", "error"}

	var attempts [][]string
	switch cs.mode {
	case "staged":
		attempts = [][]string{
			append([]string{"git", "--staged", "--pre-commit"}, common...),
			append([]string{"protect", "--staged", "--source", "."}, common...),
		}
	case "range":
		attempts = [][]string{
			append([]string{"git", "--log-opts", rangeArg(cs)}, common...),
			append([]string{"detect", "--source", ".", "--log-opts", rangeArg(cs)}, common...),
		}
	default:
		attempts = [][]string{
			append([]string{"dir", "."}, common...),
			append([]string{"detect", "--no-git", "--source", "."}, common...),
		}
	}
	var lastErr error
	for _, args := range attempts {
		_ = os.Remove(report)
		cmd := exec.Command(bin, args...)
		cmd.Dir = cs.root
		out, err := cmd.CombinedOutput()
		if err != nil {
			lastErr = fmt.Errorf("gitleaks %s: %v: %s", args[0], err, strings.TrimSpace(string(out)))
			continue
		}
		return readGitleaksReport(report, cs)
	}
	return nil, lastErr
}

// rangeArg is the A..B range a range change set was built from.
func rangeArg(cs *changeSet) string { return cs.rangeSpec }

func readGitleaksReport(report string, cs *changeSet) ([]secretHit, error) {
	data, err := os.ReadFile(report)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var findings []gitleaksFinding
	if len(strings.TrimSpace(string(data))) > 0 {
		if err := json.Unmarshal(data, &findings); err != nil {
			return nil, fmt.Errorf("reading gitleaks report: %v", err)
		}
	}
	// lines we looked at, to honor the allow marker and to keep whole-tree
	// scans to the files in the change set
	lines := map[string]map[int]string{}
	for _, f := range cs.files {
		m := map[int]string{}
		for _, l := range f.lines {
			m[l.n] = l.text
		}
		lines[f.path] = m
	}
	var hits []secretHit
	for _, fd := range findings {
		p := filepath.ToSlash(fd.File)
		if filepath.IsAbs(fd.File) {
			if rel, err := filepath.Rel(cs.root, fd.File); err == nil {
				p = filepath.ToSlash(rel)
			}
		}
		p = strings.TrimPrefix(p, "./")
		m, ok := lines[p]
		if !ok && (cs.mode == "all" || cs.mode == "files") {
			continue
		}
		if ok && strings.Contains(m[fd.StartLine], AllowSecretMarker) {
			continue
		}
		rule := fd.Description
		if rule == "" {
			rule = fd.RuleID
		}
		hits = append(hits, secretHit{File: p, Line: fd.StartLine, Rule: "gitleaks: " + rule, Match: fd.Match})
	}
	return hits, nil
}
