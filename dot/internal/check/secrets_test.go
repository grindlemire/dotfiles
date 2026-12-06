package check

import (
	"path/filepath"
	"strings"
	"testing"
)

// Fake secrets are assembled at run time so this file itself never looks
// like it holds one (to this scan, gitleaks or a forge's push protection).
func fake(parts ...string) string { return strings.Join(parts, "") }

const rnd = "q7Zr2LmX9vB4nK8sT1wY6cH3pD5fG0jA" // 32 mixed characters

func TestScanLineFinds(t *testing.T) {
	tests := []struct {
		line, rule string
	}{
		{fake("-----BEGIN ", "OPENSSH PRIVATE KEY-----"), "private key block"},
		{fake("-----BEGIN ", "RSA PRIVATE KEY-----"), "private key block"},
		{fake("-----BEGIN ", "PRIVATE KEY-----"), "private key block"},
		{fake("-----BEGIN ", "PGP PRIVATE KEY BLOCK-----"), "private key block"},
		{fake("aws_access_key_id = ", "AKIA", "Q7ZR2LMX9VB4NK8S"), "AWS access key ID"},
		{fake("aws_secret_access_key = ", rnd, "aB3dE5fG"), "AWS secret access key"},
		{fake("export GH=", "ghp_", rnd, "abcd"), "GitHub token"},
		{fake("token: ", "gho_", rnd, "WXYZ"), "GitHub token"},
		{fake("github_pat_", "11ABCDEFG0", rnd, "_", rnd, "abc"), "GitHub fine-grained token"},
		{fake("SLACK=", "xoxb-", "1234567890-", "abcdefABCDEF"), "Slack token"},
		{fake("https://hooks.slack.com/services/", "T0123ABCD/B0123ABCD/", "abcdEFGH1234"), "Slack webhook"},
		{fake("ANTHROPIC_API_KEY=", "sk-ant-", "api03-", rnd), "Anthropic API key"},
		{fake("OPENAI_API_KEY=", "sk-", "proj-", rnd, rnd), "OpenAI API key"},
		{fake("OPENAI_API_KEY=", "sk-", rnd, "abcdefghijklmnop"), "OpenAI API key"},
		{fake("stripe ", "sk_", "live_", rnd), "Stripe key"},
		{fake("stripe ", "rk_", "test_", rnd), "Stripe key"},
		{fake("whsec_", rnd), "Stripe webhook secret"},
		{fake("Authorization: Bearer ", "eyJ", "hbGciOiJIUzI1NiJ9", ".eyJ", "zdWIiOiIxMjM0NTY3ODkwIn0", ".", "dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0THsR8U"), "JWT"},
		{fake(`password = "`, "Zx9#Lq2!vR7mT4wB", `"`), "secret assignment"},
		{fake(`"apiKey": "`, "a8F3kL0qZ2mN7xB4", `"`), "secret assignment"},
		{fake(`DB_PASSWORD='`, "p4Ss9W0rDxQ2zL7k", `'`), "secret assignment"},
		{fake(`client_secret := "`, "c2VjcmV0MTIzNDU2Nzg5MGFiY2Rl", `"`), "secret assignment"},
	}
	for _, tt := range tests {
		hits := scanLine(tt.line)
		found := false
		for _, h := range hits {
			if h.Rule == tt.rule {
				found = true
				if !strings.HasSuffix(h.Match, "********") && !strings.HasPrefix(h.Match, "-----") {
					t.Errorf("%s: match %q isn't redacted", tt.rule, h.Match)
				}
			}
		}
		if !found {
			t.Errorf("scanLine(%q): rules %v, want %q", tt.line, hits, tt.rule)
		}
	}
}

func TestScanLineIgnores(t *testing.T) {
	lines := []string{
		"",
		"password = \"\"",
		`password = "changeme"`,
		`password = "${DB_PASSWORD}"`,
		`token = "{{ .token }}"`,
		`api_key = "op://dev-global/Anthropic API/ANTHROPIC_API_KEY"`,
		`ANTHROPIC_API_KEY = "op://dev-global/Anthropic API/ANTHROPIC_API_KEY"`,
		`secret_name = "github-token-for-ci"`,
		`token_path = "/home/me/.config/gh/hosts.yml"`,
		`password: "your-password-here"`,
		`GITHUB_TOKEN="$(gh auth token)"`,
		`key = "sk-ant-..."`,
		`see https://docs.example.com/sk-learn-something`,
		`task-runner-something-quite-long-and-hyphenated`,
		`the ghp_ prefix marks a classic token`,
		`-----BEGIN PUBLIC KEY-----`,
		`-----BEGIN CERTIFICATE-----`,
		`AKIAIOSFODNN7EXAMPL`, // too short
		`"tokenizer": "cl100k_base"`,
		`passwordStore = "Library/Keychains"`,
		`access_key: "ACCESS_KEY_ID_PLACEHOLDER"`,
		`sha256sum = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"`, // not under a secret-ish key
		fake(`password = "`, "Zx9#Lq2!vR7mT4wB", `" # `, AllowSecretMarker),
		fake("ghp_", rnd, "abcd ", AllowSecretMarker),
	}
	for _, l := range lines {
		if hits := scanLine(l); len(hits) > 0 {
			t.Errorf("scanLine(%q) = %v, want nothing", l, hits)
		}
	}
}

func TestEntropy(t *testing.T) {
	if e := entropy("aaaa"); e != 0 {
		t.Errorf("entropy(aaaa) = %v", e)
	}
	if e := entropy("abcd"); e != 2 {
		t.Errorf("entropy(abcd) = %v", e)
	}
}

// TestSecretScanRealReposClean runs the built-in rules over every line of
// both repos' working trees and expects no finding: legitimate content must
// not trip the scan. Skipped when the repos aren't here.
func TestSecretScanRealReposClean(t *testing.T) {
	pub, priv := realRepos(t)
	if pub == "" && priv == "" {
		t.Skip("repos not available")
	}
	n := 0
	for _, d := range []string{pub, priv} {
		if d == "" {
			continue
		}
		files, err := worktreeFiles(d)
		if err != nil {
			t.Fatal(err)
		}
		cs, err := wholeFiles(d, "all", files)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range cs.files {
			n += len(f.lines)
		}
		for _, h := range builtinSecretScan(cs) {
			t.Errorf("%s: %s:%d: %s: %s", filepath.Base(d), h.File, h.Line, h.Rule, h.Match)
		}
	}
	t.Logf("scanned %d lines", n)
}

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"ghp_abcdefghijklmnop": "ghp_ab********",
		"Zx9#Lq2!vR7mT4wB":     "Zx9#********",
		"abc":                  "a********",
	} {
		if got := redact(in); got != want {
			t.Errorf("redact(%q) = %q, want %q", in, got, want)
		}
	}
}
