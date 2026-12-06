package check

import (
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestTranslate(t *testing.T) {
	tests := []struct {
		src     string
		isDir   bool
		target  string
		kind    Kind
		tmpl    bool
		problem string // substring of a problem; "" means no problems
	}{
		// plain names and dot_
		{src: "dot_zshrc", target: ".zshrc", kind: KindFile},
		{src: "bin/tool", target: "bin/tool", kind: KindFile},
		{src: "dot_config/zsh/00-env.zsh", target: ".config/zsh/00-env.zsh", kind: KindFile},
		{src: "dot_config", isDir: true, target: ".config", kind: KindDir},
		{src: "Library/LaunchAgents/com.example.agent.plist", target: "Library/LaunchAgents/com.example.agent.plist", kind: KindFile},

		// file attributes, in chezmoi's order
		{src: "private_dot_netrc", target: ".netrc", kind: KindFile},
		{src: "private_readonly_dot_a", target: ".a", kind: KindFile},
		{src: "private_readonly_empty_executable_dot_a", target: ".a", kind: KindFile},
		{src: "executable_dot_local/bin/x", target: "executable_dot_local/bin/x", kind: KindFile, problem: "not valid for a directory"},
		{src: "dot_local/bin/executable_x", target: ".local/bin/x", kind: KindFile},
		{src: "empty_dot_hushlogin", target: ".hushlogin", kind: KindFile},

		// wrong order: chezmoi keeps the leftover prefix in the name
		{src: "dot_private_a", target: ".private_a", kind: KindFile, problem: `"private_" is left`},
		{src: "executable_private_c", target: "private_c", kind: KindFile, problem: `"private_" is left`},
		{src: "readonly_private_e", target: "private_e", kind: KindFile, problem: "private_"},
		{src: "executable_empty_t", target: "empty_t", kind: KindFile, problem: "empty_"},
		{src: "exact_x", target: "exact_x", kind: KindFile, problem: "exact_"},
		{src: "symlink_executable_w", target: "executable_w", kind: KindSymlink, problem: "executable_"},

		// create_, modify_, remove_, symlink_
		{src: "create_dot_gitconfig", target: ".gitconfig", kind: KindCreate},
		{src: "create_private_dot_q", target: ".q", kind: KindCreate},
		{src: "create_empty_dot_q", target: ".q", kind: KindCreate},
		{src: "dot_claude/modify_settings.json", target: ".claude/settings.json", kind: KindModify},
		{src: "dot_claude/modify_settings.json.tmpl", target: ".claude/settings.json", kind: KindModify, tmpl: true},
		{src: "modify_private_dot_r", target: ".r", kind: KindModify},
		{src: "modify_empty_dot_r", target: "empty_dot_r", kind: KindModify, problem: "empty_"},
		{src: "remove_dot_old", target: ".old", kind: KindRemove},
		{src: "remove_private_dot_old", target: "private_dot_old", kind: KindRemove, problem: "private_"},
		{src: "dot_claude/skills/symlink_review", target: ".claude/skills/review", kind: KindSymlink},
		{src: "symlink_dot_i.tmpl", target: ".i", kind: KindSymlink, tmpl: true},

		// scripts have no target
		{src: "run_once_before_10-install.sh", kind: KindScript},
		{src: "run_onchange_after_brew.sh.tmpl", kind: KindScript, tmpl: true},
		{src: "run_install.sh", kind: KindScript},
		{src: ".chezmoiscripts/run_once_x.sh", kind: KindScript},
		{src: ".chezmoiscripts/notascript.sh", kind: KindSpecial, problem: "must be a run_ script"},

		// suffixes
		{src: "dot_gitconfig.tmpl", target: ".gitconfig", kind: KindFile, tmpl: true},
		{src: "dot_m.literal", target: ".m", kind: KindFile},
		{src: "dot_n.tmpl.literal", target: ".n.tmpl", kind: KindFile},
		{src: "dot_o.literal.tmpl", target: ".o", kind: KindFile, tmpl: true},
		{src: "notes.tmpl.md", target: "notes.tmpl.md", kind: KindFile},

		// literal_
		{src: "literal_dot_l", target: "dot_l", kind: KindFile},
		{src: "literal_run_x.sh", target: "run_x.sh", kind: KindFile},
		{src: "dot_config/literal_exact_name", target: ".config/exact_name", kind: KindFile},
		{src: "literal_dot_dir/f", target: "dot_dir/f", kind: KindFile},
		{src: "dot_literal_x", target: ".literal_x", kind: KindFile, problem: `"literal_" is left`},
		{src: "private_literal_d/f", target: "d/f", kind: KindFile},
		{src: "create_literal_dot_x", target: "dot_x", kind: KindCreate},
		{src: "remove_dot_old.tmpl", target: ".old", kind: KindRemove},

		// directory attributes
		{src: "exact_dot_vim/vimrc", target: ".vim/vimrc", kind: KindFile},
		{src: "private_dot_ssh/config", target: ".ssh/config", kind: KindFile},
		{src: "private_dot_ssh/private_config.d/x.conf", target: ".ssh/config.d/x.conf", kind: KindFile},
		{src: "readonly_exact_d/f", target: "exact_d/f", kind: KindFile, problem: "exact_"},
		{src: "exact_private_readonly_dot_d/f", target: ".d/f", kind: KindFile},
		{src: "external_ext/dot_inner", target: "ext/dot_inner", kind: KindFile},
		{src: "external_ext/sub/private_x", target: "ext/sub/private_x", kind: KindFile},
		{src: "executable_dir/f", target: "executable_dir/f", kind: KindFile, problem: "executable_"},
		{src: "remove_dot_gone", isDir: true, target: ".gone", kind: KindRemove},

		// encrypted_ is never allowed
		{src: "encrypted_private_dot_token.age", target: ".token.age", kind: KindFile, problem: "encrypted_"},
		{src: "encrypted_dir/f", target: "encrypted_dir/f", kind: KindFile, problem: "encrypted_"},

		// special files
		{src: ".chezmoi.toml.tmpl", kind: KindSpecial, tmpl: true},
		{src: ".chezmoi.yaml.tmpl", kind: KindSpecial, tmpl: true},
		{src: ".chezmoi.ini.tmpl", kind: KindSpecial, problem: "not a chezmoi special file"},
		{src: ".chezmoiignore", kind: KindSpecial, tmpl: true},
		{src: ".chezmoiremove", kind: KindSpecial, tmpl: true},
		{src: ".chezmoiversion", kind: KindSpecial},
		{src: ".chezmoidata.toml", kind: KindSpecial},
		{src: ".chezmoidata/packages.toml", kind: KindSpecial},
		{src: ".chezmoidata/sub/more.yaml", kind: KindSpecial},
		{src: ".chezmoitemplates/header", kind: KindSpecial, tmpl: true},
		{src: ".chezmoiexternal.toml", kind: KindSpecial, tmpl: true},
		{src: ".chezmoiexternal.toml.tmpl", kind: KindSpecial, tmpl: true},
		{src: ".chezmoiexternals/x.toml", kind: KindSpecial},
		{src: "dot_config/.chezmoiignore", kind: KindSpecial, tmpl: true},
		{src: "dot_config/.chezmoi.toml.tmpl", kind: KindSpecial, tmpl: true, problem: "only allowed at the top"},
		{src: "dot_config/.chezmoidata/x.toml", kind: KindSpecial, problem: "not a chezmoi special directory"},
		{src: ".chezmoiroot", kind: KindSpecial, problem: "not a chezmoi special file"},
		{src: ".chezmoibogus", kind: KindSpecial, problem: "not a chezmoi special file"},

		// other dot files: .keep is fine, anything else is a mistake
		{src: "dot_config/foo/.keep", kind: KindIgnored},
		{src: ".gitkeep", kind: KindIgnored},
		{src: ".zshrc", kind: KindIgnored, problem: "use the dot_ prefix"},
		{src: ".config/zsh/x.zsh", kind: KindIgnored, problem: "use the dot_ prefix"},
		{src: "dot_config/.DS_Store", kind: KindIgnored, problem: "use the dot_ prefix"},
	}
	for _, tt := range tests {
		t.Run(tt.src, func(t *testing.T) {
			e := Translate(tt.src, tt.isDir)
			if e.Target != tt.target || e.Kind != tt.kind || e.Template != tt.tmpl {
				t.Errorf("Translate(%q) = target %q kind %v tmpl %v; want %q %v %v", tt.src, e.Target, e.Kind, e.Template, tt.target, tt.kind, tt.tmpl)
			}
			joined := strings.Join(e.Problems, "\n")
			switch {
			case tt.problem == "" && joined != "":
				t.Errorf("Translate(%q): unexpected problems: %s", tt.src, joined)
			case tt.problem != "" && !strings.Contains(joined, tt.problem):
				t.Errorf("Translate(%q): problems %q, want one containing %q", tt.src, joined, tt.problem)
			}
		})
	}
}

func TestTranslateExact(t *testing.T) {
	e := Translate("exact_dot_vim/exact_pack/x", false)
	want := []string{".vim", ".vim/pack"}
	if strings.Join(e.Exact, ",") != strings.Join(want, ",") {
		t.Errorf("Exact = %v, want %v", e.Exact, want)
	}
}

// TestTranslateMatchesChezmoi builds a source state with thousands of
// attribute combinations and compares Translate with `chezmoi managed`.
// It needs chezmoi on PATH and is skipped otherwise.
func TestTranslateMatchesChezmoi(t *testing.T) {
	chezmoi, err := exec.LookPath("chezmoi")
	if err != nil {
		t.Skip("chezmoi not on PATH")
	}
	tmp := t.TempDir()
	src := filepath.Join(tmp, "src")
	home := filepath.Join(tmp, "home")
	for _, d := range []string{src, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	filePfx := []string{"", "create_", "modify_", "remove_", "symlink_", "encrypted_", "private_", "readonly_", "empty_", "executable_", "dot_", "literal_", "exact_"}
	suffixes := []string{"", ".tmpl", ".literal", ".tmpl.literal", ".literal.tmpl"}
	var sources []string
	i := 0
	write := func(rel string) {
		full := filepath.Join(src, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		sources = append(sources, rel)
	}
	for _, a := range filePfx {
		for _, b := range filePfx {
			for _, c := range filePfx {
				for _, s := range suffixes {
					if c == "" && (a != "" || b != "") && s != "" {
						continue // keep the count down; suffixes are covered below
					}
					i++
					write(fmt.Sprintf("%s%s%sn%d%s", a, b, c, i, s))
				}
			}
		}
	}
	dirPfx := []string{"", "remove_", "external_", "exact_", "private_", "readonly_", "dot_", "literal_", "executable_", "create_"}
	for _, a := range dirPfx {
		for _, b := range dirPfx {
			for _, c := range dirPfx {
				i++
				dir := fmt.Sprintf("%s%s%sd%d", a, b, c, i)
				write(dir + "/private_dot_f")
				write(dir + "/sub/dot_g")
			}
		}
	}
	cmd := exec.Command(chezmoi, "--source", src, "--destination", home, "--config", filepath.Join(tmp, "none.toml"),
		"--persistent-state", filepath.Join(tmp, "state.db"), "--cache", filepath.Join(tmp, "cache"),
		"managed", "--include", "files,symlinks,remove")
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("chezmoi managed: %v\n%s", err, out)
	}
	want := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		want[l] = true
	}
	got := map[string]string{}
	for _, s := range sources {
		e := Translate(s, false)
		switch e.Kind {
		case KindFile, KindCreate, KindModify, KindSymlink, KindRemove:
			got[e.Target] = s
		}
	}
	var diffs []string
	for target, s := range got {
		if !want[target] {
			diffs = append(diffs, fmt.Sprintf("we say %s -> %s; chezmoi doesn't list it", s, target))
		}
	}
	numRE := regexp.MustCompile(`[nd][0-9]+`)
	byNum := map[string][]string{}
	for target, s := range got {
		n := numRE.FindString(path.Base(path.Dir(s)) + "/" + path.Base(s))
		byNum[n] = append(byNum[n], s+" -> "+target)
	}
	for target := range want {
		if _, ok := got[target]; !ok {
			n := numRE.FindString(path.Base(path.Dir(target)) + "/" + path.Base(target))
			diffs = append(diffs, fmt.Sprintf("chezmoi lists %s; we produce %v", target, byNum[n]))
		}
	}
	sort.Strings(diffs)
	if len(diffs) > 0 {
		if len(diffs) > 40 {
			diffs = append(diffs[:40], "...")
		}
		for i := range diffs {
			diffs[i] = truncate(diffs[i], 300)
		}
		t.Errorf("%d differences from chezmoi (of %d sources):\n%s", len(diffs), len(sources), strings.Join(diffs, "\n"))
	}
	t.Logf("compared %d source names with chezmoi", len(sources))
}
