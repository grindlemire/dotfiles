package check

import (
	"fmt"
	"path"
	"strings"
)

// Kind is what a chezmoi source entry turns into in $HOME.
type Kind int

const (
	KindDir     Kind = iota // a directory
	KindFile                // a regular file
	KindCreate              // create_: written once if missing
	KindModify              // modify_: a script that edits the target
	KindRemove              // remove_: chezmoi deletes the target
	KindSymlink             // symlink_: the target is a symlink
	KindScript              // run_: a script, no target
	KindSpecial             // .chezmoi* files and everything under .chezmoidata/ and friends: no target
	KindIgnored             // a dot file chezmoi skips (.keep, .gitkeep, ...): no target
)

func (k Kind) String() string {
	switch k {
	case KindDir:
		return "directory"
	case KindFile:
		return "file"
	case KindCreate:
		return "create_ file"
	case KindModify:
		return "modify_ script"
	case KindRemove:
		return "remove_ entry"
	case KindSymlink:
		return "symlink"
	case KindScript:
		return "script"
	case KindSpecial:
		return "chezmoi special file"
	case KindIgnored:
		return "ignored file"
	}
	return "unknown"
}

// HasTarget says whether the entry puts something at a path in $HOME.
func (k Kind) HasTarget() bool {
	switch k {
	case KindScript, KindSpecial, KindIgnored:
		return false
	}
	return true
}

// Entry is one source path translated to its target.
type Entry struct {
	Source   string // path relative to the source root (home/), slash separated
	Target   string // path relative to $HOME; empty when Kind has no target
	Kind     Kind
	Template bool     // .tmpl suffix, or a file chezmoi always reads as a template
	Exact    []string // targets of exact_ directories on the way (including this one)
	Problems []string // naming mistakes; empty when the name is valid for us
}

// Attribute prefixes chezmoi understands, in the order it parses them, per
// target type (https://www.chezmoi.io/reference/source-state-attributes/).
var (
	dirPrefixes     = []string{"remove_", "external_", "exact_", "private_", "readonly_", "dot_"}
	filePrefixes    = []string{"encrypted_", "private_", "readonly_", "empty_", "executable_", "dot_"}
	createPrefixes  = []string{"encrypted_", "private_", "readonly_", "empty_", "executable_", "dot_"}
	modifyPrefixes  = []string{"encrypted_", "private_", "readonly_", "executable_", "dot_"}
	removePrefixes  = []string{"dot_"}
	symlinkPrefixes = []string{"dot_"}

	// every attribute prefix, to catch ones left over in a name (wrong order,
	// or not valid for this kind of entry).
	allPrefixes = []string{
		"after_", "before_", "create_", "dot_", "empty_", "encrypted_", "exact_",
		"executable_", "external_", "literal_", "modify_", "once_", "onchange_",
		"private_", "readonly_", "remove_", "run_", "symlink_",
	}
)

// Special names chezmoi reads at the root of the source state.
var (
	rootSpecialDirs = map[string]bool{
		".chezmoidata": true, ".chezmoitemplates": true, ".chezmoiscripts": true, ".chezmoiexternals": true,
	}
	configFormats = map[string]bool{"json": true, "jsonc": true, "toml": true, "yaml": true}
)

// specialFile classifies a name starting with ".chezmoi". It returns whether
// the name is one chezmoi knows, whether chezmoi reads it as a template, and
// whether it may appear below the root.
func specialFile(name string) (known, template, belowRoot bool) {
	switch name {
	case ".chezmoiignore", ".chezmoiremove":
		return true, true, true
	case ".chezmoiversion":
		return true, false, false
	}
	if rest, ok := strings.CutPrefix(name, ".chezmoi."); ok {
		// .chezmoi.<format>.tmpl: the config file template
		if f, ok := strings.CutSuffix(rest, ".tmpl"); ok && configFormats[f] {
			return true, true, false
		}
		return false, false, false
	}
	if rest, ok := strings.CutPrefix(name, ".chezmoidata."); ok {
		return configFormats[rest], false, false
	}
	if rest, ok := strings.CutPrefix(name, ".chezmoiexternal."); ok {
		// .chezmoiexternal.<format>, always a template; .tmpl also accepted
		f := strings.TrimSuffix(rest, ".tmpl")
		return configFormats[f], true, true
	}
	return false, false, false
}

// ignoredDotFiles are dot files that conventionally keep an empty directory
// in git. chezmoi skips every name starting with "." that isn't special.
var ignoredDotFiles = map[string]bool{".keep": true, ".gitkeep": true}

// Translate turns a path under the source root (home/) into its target. It
// never fails: problems with the name are listed in Entry.Problems. isDir says
// whether the last component is a directory.
func Translate(src string, isDir bool) Entry {
	src = strings.Trim(path.Clean(strings.ReplaceAll(src, "\\", "/")), "/")
	e := Entry{Source: src}
	parts := strings.Split(src, "/")
	var target []string
	external := false // inside an external_ directory: names are literal
	for i, part := range parts {
		last := i == len(parts)-1
		top := i == 0
		if external {
			target = append(target, part)
			if last {
				e.Kind = KindFile
				if isDir {
					e.Kind = KindDir
				}
			}
			continue
		}
		if strings.HasPrefix(part, ".") {
			// special files and dot files: no target, nothing below them
			// is translated
			e.Kind, e.Template = classifyDot(part, top, last, isDir, parts, &e)
			return e
		}
		if !last || isDir {
			name, attrs := parseDir(part, &e)
			if attrs["external_"] {
				external = true
			}
			target = append(target, name)
			if attrs["exact_"] {
				e.Exact = append(e.Exact, path.Join(target...))
			}
			if last {
				e.Kind = KindDir
				if attrs["remove_"] {
					e.Kind = KindRemove
				}
			}
			continue
		}
		name, kind, tmpl := parseFile(part, &e)
		e.Kind = kind
		e.Template = tmpl && kind != KindRemove // chezmoi never reads a remove_ file
		target = append(target, name)
	}
	if e.Kind.HasTarget() {
		e.Target = path.Join(target...)
	}
	return e
}

// classifyDot handles a path component starting with ".".
func classifyDot(part string, top, last, isDir bool, parts []string, e *Entry) (Kind, bool) {
	if top && rootSpecialDirs[part] && (!last || isDir) {
		if part == ".chezmoiscripts" && !(len(parts) == 1) {
			// scripts: the last component must be a run_ script
			name := parts[len(parts)-1]
			if !isDir && !strings.HasPrefix(name, "run_") && !strings.HasPrefix(name, ".") {
				e.Problems = append(e.Problems, fmt.Sprintf("%s: everything in .chezmoiscripts/ must be a run_ script", name))
			}
			if !isDir && strings.HasPrefix(name, "run_") {
				_, _, tmpl := parseFile(name, e)
				return KindScript, tmpl
			}
		}
		// .chezmoitemplates/ holds templates; .chezmoidata/ holds data files
		return KindSpecial, part == ".chezmoitemplates" && !isDir && len(parts) > 1
	}
	if strings.HasPrefix(part, ".chezmoi") {
		if !last || isDir {
			e.Problems = append(e.Problems, fmt.Sprintf("%s: not a chezmoi special directory (or not at the top of home/)", part))
			return KindSpecial, false
		}
		known, tmpl, belowRoot := specialFile(part)
		switch {
		case !known:
			e.Problems = append(e.Problems, fmt.Sprintf("%s: not a chezmoi special file", part))
		case !top && !belowRoot:
			e.Problems = append(e.Problems, fmt.Sprintf("%s: only allowed at the top of home/", part))
		}
		return KindSpecial, tmpl
	}
	if last && !isDir && ignoredDotFiles[part] {
		return KindIgnored, false
	}
	e.Problems = append(e.Problems, fmt.Sprintf("%s: chezmoi ignores names starting with \".\"; use the dot_ prefix", part))
	return KindIgnored, false
}

// parseDir strips directory attribute prefixes.
func parseDir(part string, e *Entry) (string, map[string]bool) {
	attrs := map[string]bool{}
	name, literal := stripPrefixes(part, dirPrefixes, attrs)
	if literal {
		return name, attrs
	}
	if attrs["dot_"] {
		name = "." + name
	}
	checkName(part, name, attrs, "directory", e)
	return name, attrs
}

// parseFile strips file attribute prefixes and suffixes.
func parseFile(part string, e *Entry) (name string, kind Kind, template bool) {
	attrs := map[string]bool{}
	name = part
	kind = KindFile
	literal := false
	if rest, ok := strings.CutPrefix(name, "literal_"); ok {
		name, literal = rest, true
	}
	if !literal {
		var prefixes []string
		switch {
		case strings.HasPrefix(name, "create_"):
			kind, name, prefixes = KindCreate, name[len("create_"):], createPrefixes
		case strings.HasPrefix(name, "modify_"):
			kind, name, prefixes = KindModify, name[len("modify_"):], modifyPrefixes
		case strings.HasPrefix(name, "remove_"):
			kind, name, prefixes = KindRemove, name[len("remove_"):], removePrefixes
		case strings.HasPrefix(name, "run_"):
			kind, name = KindScript, name[len("run_"):]
			if r, ok := strings.CutPrefix(name, "once_"); ok {
				name = r
			} else if r, ok := strings.CutPrefix(name, "onchange_"); ok {
				name = r
			}
			if r, ok := strings.CutPrefix(name, "before_"); ok {
				name = r
			} else if r, ok := strings.CutPrefix(name, "after_"); ok {
				name = r
			}
		case strings.HasPrefix(name, "symlink_"):
			kind, name, prefixes = KindSymlink, name[len("symlink_"):], symlinkPrefixes
		default:
			prefixes = filePrefixes
		}
		if kind == KindScript {
			prefixes = nil
		}
		name, literal = stripPrefixes(name, prefixes, attrs)
		if attrs["dot_"] {
			name = "." + name
		}
	}
	// suffixes: .literal stops suffix parsing; .tmpl marks a template (and a
	// .literal before it is dropped too, as chezmoi does). literal_ is only
	// special at the very start of a name.
	switch {
	case strings.HasSuffix(name, ".literal"):
		name = strings.TrimSuffix(name, ".literal")
	case strings.HasSuffix(name, ".tmpl"):
		template = true
		name = strings.TrimSuffix(name, ".tmpl")
		name = strings.TrimSuffix(name, ".literal")
	}
	if !literal {
		checkName(part, name, attrs, kind.String(), e)
	}
	if name == "" || name == "." {
		e.Problems = append(e.Problems, fmt.Sprintf("%s: empty target name", part))
	}
	return name, kind, template
}

// stripPrefixes strips attribute prefixes in order. A literal_ met before
// dot_ ends the parsing and is dropped: what follows is the name as is.
func stripPrefixes(name string, prefixes []string, attrs map[string]bool) (string, bool) {
	for _, p := range prefixes {
		if rest, ok := strings.CutPrefix(name, "literal_"); ok {
			return rest, true
		}
		if rest, ok := strings.CutPrefix(name, p); ok {
			attrs[p] = true
			name = rest
		}
	}
	return name, false
}

// checkName reports names we don't allow even though chezmoi would accept
// them: encrypted_ (we never commit encrypted secrets) and attribute prefixes
// left in the target name (wrong order, or not valid for this kind).
func checkName(part, name string, attrs map[string]bool, kind string, e *Entry) {
	if attrs["encrypted_"] {
		e.Problems = append(e.Problems, fmt.Sprintf("%s: encrypted_ is not allowed: secrets live in 1Password, never in git", part))
	}
	bare := strings.TrimPrefix(name, ".")
	for _, p := range allPrefixes {
		if strings.HasPrefix(bare, p) {
			if p == "encrypted_" {
				e.Problems = append(e.Problems, fmt.Sprintf("%s: encrypted_ is not allowed: secrets live in 1Password, never in git", part))
				break
			}
			e.Problems = append(e.Problems, fmt.Sprintf(
				"%s: %q is left in the target name %q (wrong order, or not valid for a %s); reorder the prefixes or use literal_",
				part, p, name, kind))
			break
		}
	}
}
