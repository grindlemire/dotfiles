package apply

import (
	"io/fs"
	"os"
	"path/filepath"

	"github.com/grindlemire/dotfiles/dot/internal/config"
)

// Adoptable is a managed target that dots adopt can take over while keeping
// what the user had there: its contents move to Local, a machine-local file
// the managed config includes, and the managed file takes the target's place.
type Adoptable struct {
	Target    string      // absolute
	Local     string      // absolute
	LocalMode fs.FileMode // the local file's mode; 0 keeps the original's
	DirMode   fs.FileMode // mode for Local's folder, when adopt has to make it
	How       string      // how the managed config reads Local, for messages
}

// adoptables is the table of targets dots adopt knows, relative to $HOME.
var adoptables = []Adoptable{
	// The managed git config includes local.gitconfig last, so its settings
	// win as they did. Relative include paths in the moved file stay valid:
	// git resolves them against the including file's folder, and the local
	// file sits in the same folder as the original.
	{Target: ".config/git/config", Local: ".config/git/local.gitconfig", DirMode: 0o755,
		How: "the managed git config includes it last, so its settings still win"},
	// The managed ssh config includes config.d/*.conf first and ssh takes the
	// first value it finds, so 00-local.conf (sorting first) still wins. ssh
	// resolves relative Include paths against ~/.ssh whichever file holds
	// them, and a Host or Match block left open at the end of an included
	// file ends there, so the moved file means what it did. ssh refuses
	// config files others can write: the local file is 0600 and config.d
	// 0700, as both sources make it (private_config.d).
	{Target: ".ssh/config", Local: ".ssh/config.d/00-local.conf", LocalMode: 0o600, DirMode: 0o700,
		How: "the managed ssh config includes it first, so its settings still win"},
}

// AdoptableFor returns the table entry for an absolute target path.
func AdoptableFor(target string) (Adoptable, bool) {
	return adoptableIn(config.Home(), target)
}

// AdoptableTargets lists the targets dots adopt knows (absolute).
func AdoptableTargets() []string {
	var t []string
	for _, a := range adoptables {
		t = append(t, filepath.Join(config.Home(), a.Target))
	}
	return t
}

func adoptableIn(home, target string) (Adoptable, bool) {
	for _, a := range adoptables {
		if filepath.Join(home, a.Target) == target {
			a.Target = target
			a.Local = filepath.Join(home, a.Local)
			return a, true
		}
	}
	return Adoptable{}, false
}

// AdoptSkipMessage is the skip line for a target dots adopt can take over:
// the usual message, ending with the adopt hint.
func AdoptSkipMessage(target string) string {
	return SkipMessage(target) + "; to keep its settings: dots adopt " + config.Collapse(target)
}

// IsRegular reports whether p is a regular file (not a link or a folder).
func IsRegular(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}
