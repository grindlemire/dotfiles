# dots: interfaces between the program and the repos

This is the contract the `dots` program (in this `dot/` folder) and the
chezmoi sources (`home/` here and in the private repo) are built against.
Change it in the same review as any code or config that depends on it.

## Locations

| What | Default | Override |
|---|---|---|
| Public repo clone | `~/dotfiles` (may be a symlink to the real clone) | `public_dir` in dots' config |
| Private repo clone | `~/dotfiles-private` (may be a symlink) | `private_dir` |
| dots' own config | `~/.config/dots/config.toml` | `DOTS_CONFIG` env var |
| Public chezmoi config (records `sourceDir` = the public clone; see Safe apply) | `~/.config/chezmoi/chezmoi.toml` | n/a |
| Private chezmoi config | `~/.config/chezmoi-private/chezmoi.toml` | n/a |
| Private chezmoi state | `~/.config/chezmoi-private/chezmoistate.boltdb` | n/a |
| Runtime files (1Password session cache) | `$XDG_RUNTIME_DIR/dots` on Linux, `$TMPDIR/dots-$UID` on macOS (0700) | n/a |
| Fetch stamp for the "behind" reminder | `~/.cache/dots/fetched` | n/a |

dots' config (`~/.config/dots/config.toml`):

```toml
user = "grindlemire"          # whose dotfiles: GitHub/GitStack owner
profile = "full"              # full | corp
public_dir = "~/dotfiles"
private_dir = "~/dotfiles-private"
public_remote = "https://gitstack.sh/grindlemire/dotfiles.git"
private_remote = "https://gitstack.sh/grindlemire/dotfiles-private.git"
```

Both chezmoi sources have `.chezmoiroot` = `home`. dots runs chezmoi as
`chezmoi --source <repo> --config <cfg> [--persistent-state <state>] <verb>`.
The public source uses chezmoi's default config and state paths; dots writes
`sourceDir` into that config so it names the public clone.

## Facts and data (both sources)

chezmoi data keys, set by `home/.chezmoi.toml.tmpl` in each source:

| Key | Type | Set by |
|---|---|---|
| `.chezmoi.os` | `darwin` / `linux` | chezmoi |
| `.omarchy` | bool | template: Linux and `~/.local/share/omarchy` exists |
| `.gui` | bool | `promptBoolOnce`; dots passes `--promptBool gui=<v>` |
| `.profile` | `full` / `corp` | `promptStringOnce`; dots passes `--promptString profile=<v>` (corp never runs chezmoi, so in practice always `full`) |
| `.signing_key` | string, may be empty | public source only: `promptStringOnce` (SSH public key for git signing, blank to skip), defaulting to the `user.signingkey` git already has on the machine; dots never sets it, so when chezmoi mustn't prompt (see below) it keeps that default. On macOS with 1Password installed, git signs through 1Password (`op-ssh-sign`) only when the key isn't a file with its private half on disk (a literal key, or a `.pub` alone); a file key signs with `ssh-keygen` |
| `.extras` | bool | public source only: `promptBoolOnce`, default yes on macOS and no elsewhere; links `~/.config/mise/conf.d/20-extras.toml` (tools only some machines want). A config written before this key existed counts as that default |
| `.name`, `.email` | string | public source only: `promptStringOnce` (git identity; defaults `grindlemire` / `grindlemire@gmail.com`); when chezmoi mustn't prompt it takes the defaults |

chezmoi matches `--promptBool`/`--promptString` on the prompt text, so the
prompts dots answers with those flags (`gui`, `profile`) have their key as
their text. The others say what they ask (`.signing_key`, `.name`, `.email`,
`.extras`): dots never passes them, and a run that mustn't prompt takes their
defaults through `--promptDefaults`.

`chezmoi init` prompts only in a real run on a terminal without `--yes`.
Under `--yes`, under `--dry-run`, or when stdin isn't a terminal (asked of
the terminal driver, so `/dev/null` doesn't count), dots passes `--no-tty
--promptDefaults`.

Both config templates set `mode = "symlink"`.

Environment dots sets for chezmoi and its scripts: `DOT_YES=1` under `--yes`
(scripts may then install packages without asking), `DOT_PUBLIC_DIR`,
`DOT_PRIVATE_DIR`, `DOT_PROFILE`, and `DOTS_SKIP_TOOLS=1` when it is set in
dots' own environment. Scripts must work when run by plain `chezmoi apply`
too (treat a missing `DOT_YES` as "ask"). The internal `DOT_*` variables
kept their names when the program became `dots`; only `DOTS_CONFIG` and
`DOTS_SKIP_TOOLS` use `DOTS_`.

`DOTS_SKIP_TOOLS=1` (for tests) makes `run_onchange_after_10-packages` skip
package installs and `run_onchange_after_20-mise` skip `mise install`; each
prints one line and leaves no pending marker. The scripts render the
variable's value, so a later run without it installs. mise itself is still
installed by `dots init`.

Public templates never branch on hostnames. Private templates may.

## Safe apply (the never-destructive rule)

`dots apply` never lets chezmoi overwrite something it didn't put there. Before
applying a source, dots reads `chezmoi status --path-style absolute`, `chezmoi
managed --path-style all --format json` and chezmoi's entry state (`chezmoi
state dump`), and applies only targets that are safe:

- the target does not exist; or
- the target is a symlink whose destination is missing, or points into either
  repo clone (including legacy links from the old install scripts; a clone
  path that is itself a symlink, such as `~/dotfiles`, matches both ways); or
- the target is seen through a parent folder that is such a link (repo
  content, replaced along with the parent); or
- chezmoi's status first column is a space and the target still matches
  chezmoi's entry-state record for it: a real file whose contents hash, or a
  symlink whose destination hash, equals the record's `contentsSHA256`
  (unchanged since chezmoi last wrote it; the first column is also a space for
  targets chezmoi never wrote, and a record alone may come from another
  chezmoi source sharing the state, so neither is enough alone); or
- the target already has the intended content (a real file whose bytes equal
  the source file, or the rendered template); or
- the target is an existing real folder where the source is a folder (chezmoi
  only sets its mode), unless the source is `exact_`.

Every other target is skipped. `dots apply` reports it in its Files group as
`! <path> is already there and isn't from dots, so dots leaves it alone` with
`fix: dots apply --force <path> (replaces it; move it aside first to keep a
copy)`; targets inside a skipped folder, `modify_` targets included, are
skipped with it and counted in one line. Scripts (`run_*`) always run. A
`modify_` target runs unless it is inside a skipped folder or is a symlink
pointing outside both repo clones (chezmoi would replace the link with a
regular file and cut it from the file it points to); that is reported as
`! <path> is a link to <dest>, outside the dotfiles, so dots leaves it alone`
with `fix: dots apply --force <path> (replaces the link with a file)`.
Some targets depend on another target of the same source and are skipped
while it is skipped (or inside a skipped folder): `~/.gitconfig` (the
`create_` target) is not created while `~/.config/git/config` is skipped,
reported as `· ~/.gitconfig waits for ~/.config/git/config: it would split
git config --global writes away from the existing ~/.config/git/config` (git
writes `--global` settings to `~/.gitconfig` when it exists, and to the XDG
file only when it doesn't). `dots status` prints each skip as one line
instead: `skip: <path> exists and isn't managed by dots; move it aside or run
dots apply --force <path>`, and likewise for the other two.
dots then applies in two passes, each running `chezmoi apply --force
--recursive=false <safe targets...>` in chezmoi's status order: first the
files, folders, links and `modify_` targets of every source (public, then
private), then the `run_` scripts of every source (scripts run when named as
targets). A script may read files from either source (`20-mise.sh` runs
`mise install`, which reads the private mise `conf.d` too), so it never sees
the other source's files out of date; a `run_before_` script runs after the
files too. `dots init` offers `dots adopt` once every source's files are
applied, before the scripts, so a failing script doesn't stop the offer.
`--force <path>...` applies named targets anyway (on a corp machine it moves
what is there to `<path>.before-dots` first). `--dry-run` prints the plan (the
files it would update, the skips, and the setup scripts that would run, named
without their number and `.sh`) and changes nothing; `-v` adds `chezmoi diff`
of the safe targets. After a real run the summary line says to open a new
terminal when a shell file (`~/.zshrc`, `~/.config/zsh/*`) changed.

### Adopting a skipped config (`dots adopt`)

Two skipped targets leave a machine half set up, because the managed file
is what includes the files dots adds next to it. `dots adopt <path>...`
takes such a target over while keeping what it says. It knows only these
(any other path is refused, saying that `dots apply --force <path>` replaces
a file outright, without keeping a copy):

| Target | Its contents move to | Why the old settings still win |
|---|---|---|
| `~/.config/git/config` | `~/.config/git/local.gitconfig` (the original's mode) | the managed config includes it last; relative include paths stay valid (same folder) |
| `~/.ssh/config` | `~/.ssh/config.d/00-local.conf` (0600; `config.d` made 0700 if missing) | the managed config includes `config.d/*.conf` first, and ssh takes the first value; ssh resolves relative `Include`s against `~/.ssh` anyway |

It adopts only a regular file that the safe apply skips (the plan of the
source that manages it lists it as a skip). It refuses, changing nothing,
when the path is missing, a link, inside a skipped folder, or not skipped;
when the local file exists (`merge <path> into it by hand or move it aside`);
and when `<path>.before-dots` exists (`move it somewhere else first`, as for
the chezmoi config). On a corp machine it refuses: there is no chezmoi.

The steps keep the original readable at its path until the managed file
replaces it:

1. copy the target to `<path>.before-dots` (created exclusively, same mode);
2. copy it to the local file (created exclusively);
3. `chezmoi apply --force --recursive=false <path>`, plus any target held
   back only because this one was skipped and still missing (`~/.gitconfig`,
   which also keeps `git config --global` writes off the managed link).

If step 3 fails, dots writes the original back to the target (temp file and
rename), checks it reads back the same, and only then removes the copies it
made; if that fails too, it says where both copies are. `--dry-run` runs the
checks and prints the steps.

Every skip for a target in that table that is a regular file has the fix
`dots adopt <path> (keeps its settings)` (in `dots status`, the skip line
ends with `; to keep its settings: dots adopt <path>`). `dots init` (full
profile), once every source's files are applied, offers each such skipped
target, one question per file, defaulting to no: `Adopt <path>? Its contents
move to <local file> and keep working, the managed file takes its place, and
a copy is kept at <path>.before-dots.` It never adopts under `--yes` or without a
terminal (it says so and names `dots adopt <path>`); under `--dry-run` it
prints what adopting would do. "A terminal" means stdin, where the answers
are read, for this and every other question dots asks: stdout may be a pipe
(`dots init 2>&1 | tee log` still asks). When the safe apply fails, it
offers nothing and says so for each target it would have offered.

The public source shares chezmoi's default config and state, so before its
`chezmoi init`, `dots init` checks `~/.config/chezmoi/chezmoi.toml`. If it exists
and belongs to another source (its top-level `sourceDir`, symlinks resolved,
isn't the public clone; or it names none and chezmoi's default source
`~/.local/share/chezmoi` exists and isn't the clone), `dots init` stops and says
how to move that setup aside or point it at the repo. `dots init --force` moves
`chezmoi.toml` and `chezmoistate.boltdb` to `*.before-dots` first (never over an
existing `.before-dots`). After `chezmoi init`, dots adds `sourceDir = "<public
clone>"` at the top of the generated config when it names none, so the config
says whose it is (and plain `chezmoi` commands find the repo).

Scripts that install or add anything ask first: `DOT_YES=1` proceeds; with a
terminal they list what they would install or add and ask once; otherwise they
say so, skip and exit 0. Because `run_onchange_` scripts run again only when
their rendered content changes, a skip (or a failed install) touches
`~/.cache/dots/pending/<script>` (`$XDG_CACHE_HOME` if set), and the script
renders that file's modification time, so the next apply runs it again.
Finishing (or the user answering no) leaves the marker alone: removing it
would change the rendered script once more, and the next apply would run it
again for nothing.

Scripts print in the dots layout (`dot/internal/ui`) through
`home/.chezmoitemplates/ui.sh`, included with `{{ template "ui.sh" . }}`. The
private repo keeps an identical copy at the same path, since a chezmoi source
can't include the other's templates. Installers (brew, pacman, apt, mise, gh and the like)
run with their output captured; it shows only when one fails, above the
`fix:` line. A script with nothing to do prints one line.

## Include points (public owns, private fills)

| Area | Public target | Private target |
|---|---|---|
| git | `~/.config/git/config` (plain: behaviour only, then `[include] path = ~/.config/git/identity`, `[include] path = ~/.config/git/private.gitconfig`, `[include] path = ~/.config/git/local.gitconfig` (machine-local, never tracked; `dots adopt` moves a pre-existing config there) and, last, `[include] path = ~/.config/git/orgs.gitconfig` (per-org identities, last so they win over a `[user]` that adopt carried into `local.gitconfig`), all ignored by git when missing), `~/.config/git/identity` (template, full only: name, email, signing, `allowed_signers`), `~/.config/git/ignore`, and `~/.gitconfig` as `create_` only (made empty if missing, never managed after: tools such as gs, gh and gcloud write there) | `~/.config/git/private.gitconfig`, `~/.config/git/orgs.gitconfig` |
| ssh | `~/.ssh/config` with `Include ~/.ssh/config.d/*.conf` first (ssh takes the first value it finds, so `config.d/00-local.conf`, machine-local and never tracked, sorts first and wins; `dots adopt` moves a pre-existing config there); `~/.ssh/config.d` is 0700 in both sources (`private_config.d`) | `~/.ssh/config.d/*.conf` |
| zsh | `~/.zshrc` sources `~/.config/zsh/*.zsh` in name order, then `~/.config/zsh/private.zsh`, then `~/.config/zsh/local.zsh` (never tracked) | `~/.config/zsh/private.zsh` |
| mise | `~/.config/mise/conf.d/10-dotfiles.toml`, plus `15-linux.toml` on Linux and `20-extras.toml` where `.extras` | `~/.config/mise/conf.d/50-private.toml` |
| Claude settings | `home/dot_claude/modify_settings.json` sets public keys | same name in the private source sets private keys (hooks appended per event if an equivalent entry is missing: identical JSON, or a match on the tool's own identity rule, so a hook a tool installed itself is not added twice) |

Neither source manages a target the other manages. `dots check` enforces this.

`dots doctor` (full) checks each `includeIf` in `orgs.gitconfig`: it makes a
throwaway repo where the condition holds (inside the `gitdir:` folder, or with
a remote matching `hasconfig:remote.*.url:`), removes it after, and warns when
the email, signing key or `core.sshCommand` git uses there differ from the
identity file's, as when a `[user]` in `~/.gitconfig` (read last) wins. A
problem several conditions share is one line. A folder missing on the machine
is skipped, not created.

## Commands and flags

| Command | Flags |
|---|---|
| `dots init [user]` | `--profile full\|corp`, `--gui=true\|false` (default: guess), `--yes` (never prompt: accept defaults, allow non-interactive package installs, skip logins), `--no-private`, `--public-remote URL`, `--private-remote URL`, `--dry-run`, `-v` (with `--dry-run`, also show each file's changes), `--force` (move a foreign chezmoi config and state aside to `*.before-dots` instead of stopping; see Safe apply) |
| `dots apply` | `--dry-run`, `-v` (name every file; with `--dry-run`, also show each file's changes), `--force <path>...`, `--public-only`, `--private-only` |
| `dots update` | `--dry-run` |
| `dots upgrade` | |
| `dots add <path>` | `--public`, `--private` (skip the question), `--dry-run` |
| `dots adopt <path>...` | `--dry-run` (take over a skipped git or ssh config, keeping its contents; see Safe apply) |
| `dots check` | `--staged` (default in hooks), `--range A..B` (CI), `--all` (whole tree), `--repo public\|private`, `-v` (how each template was checked) |
| `dots status`, `dots unmanaged` | |
| `dots doctor` | `-v` (print every check, not just the problems) |
| `dots behind` | `--quiet` (prints only when a repo is behind; never touches the network) |
| `dots fetch` | `--background` (detach; also writes the fetch stamp) |
| `dots sec ...` | see Secrets |
| `dots relay [install\|uninstall\|status]` | |
| `dots version` | |

`dots init` and `dots update` fetch a clone that already exists and
fast-forward it when it is clean and on its default branch. A clone with
local edits, on another branch, or with commits of its own is reported and
left as it is. Under `--dry-run`, `dots init` doesn't fetch and `dots update`
fetches but moves nothing; both say how many new commits a fast-forward would
bring as of that fetch. `dots update` then runs the safe apply; new tools and
packages come from the setup scripts it runs (`20-mise` names the missing
tools and asks), not from a `mise install` of its own.

`dots init --dry-run` writes nothing outside temporary folders, which it
removes: chezmoi init runs on copies of the chezmoi config and state there.
When chezmoi isn't installed and a repo is cloned, it fetches chezmoi's
latest release (checksum verified) into a temporary folder for the plan and
says so. If that fetch fails, it says installing chezmoi is the first change
and a dry run after that shows the rest.

`dots status` reads the same plan as the safe apply: per repo, whether it
has uncommitted changes, the files `dots apply` would change and the setup
steps it would run, and, one line each, the targets it leaves alone, with
the command that takes each over (`dots adopt` where it applies).

Questions dots asks itself (installing a missing tool, the gh login,
adopting a config) read the answer from stdin. Without a terminal there,
or when no answer can be read, the answer is no, whatever the question's
default: dots prints the question with `no terminal to ask; skipping` and
goes on without it. `--yes` answers yes where the command has it (and
never adopts).

Exit codes: 0 success, 1 failure, 2 usage error. Every command that changes
anything supports `--dry-run` or is itself read-only.

Code layout: `cmd/dots/main.go` dispatches to `internal/<command>.Main(args
[]string) int`. `internal/config` loads dots' config. Each `internal/`
package owns its command; shared helpers go in `internal/run` (running
processes) and `internal/fsx` (safe linking).

`gs` always means GitStack's gs. On Linux `/usr/bin/gs` is often
Ghostscript, which can sit at its interactive prompt, so dots runs or
reports a gs only after `run.GitStack` has found it: the first gs on PATH,
then `~/.local/bin/gs`, whose `gs --version` (stdin on `/dev/null`, a 5s
timeout) prints a line starting `gs ` (`gs version X`; Ghostscript prints a
bare version).

## Corp profile

`dots init --profile corp` does not install or run chezmoi or mise and never
touches the private repo. It clones the public repo anonymously (GitHub mirror
by default) and links, with the safe-apply rule above:

| Source (in `home/`) | Target |
|---|---|
| `dot_zshrc` | `~/.zshrc` |
| `dot_config/zsh/*.zsh` | `~/.config/zsh/*.zsh` |
| `dot_config/git/config` | `~/.config/git/config` |

These sources must stay plain files: no `.tmpl`, no chezmoi attributes other
than the `dot_` prefix, no secrets, nothing that requires my tools. Shell code
checks for each tool (`(( $+commands[fzf] ))`) and skips itself if missing; OS
differences are handled at run time.

## Secrets (`dots sec`)

- Store: 1Password (an Individual plan is enough). Vaults `dev-global` and
  `dev-<machine>`: the split only keeps things organized; nothing enforces
  which machine reads which vault.
- Profiles: `<private_dir>/profiles/<name>.toml` (name: letters, digits, `.`,
  `_`, `-`). Only `[env]` and `[ssh]` are allowed; unknown keys are an error.

  ```toml
  [env]   # ENV_NAME = secret reference
  ANTHROPIC_API_KEY = "op://dev-global/Anthropic API/ANTHROPIC_API_KEY"

  [ssh]   # optional: keys to load into the session agent
  keys = ["op://dev-{{machine}}/ssh/private key"]
  ```

- Refs must start with `op://`, have vault, item and field, and contain no
  braces or line breaks. `{{machine}}` in a ref is replaced with this
  machine's name: the short hostname (up to the first `.`), lowercased;
  `$DOT_MACHINE` overrides it. So `dev-{{machine}}` names the machine's own
  vault without putting hostnames in profiles.
- `<private_dir>/dot.toml`:

  ```toml
  [relay]
  addr = "host:port"   # the laptop's tailnet name; port defaults to 7419
  ```

- Unlock order, first that works; all refs of one command are read in one
  round (one `op inject`, or one relay request), so at most one prompt:
  1. local `op` usable without a password: `op whoami` succeeds; or a cached
     session token (step 3) that `op whoami` still accepts; or the 1Password
     app's CLI integration is on (then `op` asks the app, which uses Touch
     ID). The integration is detected from the app's settings file
     (`developers.cliSharedLockState.enabled`); `DOT_SEC_OP_APP=1|0`
     overrides the guess. Once a local method is chosen its errors are final.
  2. relay at `[relay] addr`: `POST /read` over plain HTTP on the tailnet,
     connect timeout 1.5s, no HTTP proxy. Unreachable or 403 falls through to
     step 3; any other relay error is final.
  3. `op signin --account <user uuid> --raw` (account: the one matching
     `$OP_ACCOUNT`, else the first in `op account list`), only when stdin is
     a terminal; op asks for the password itself. The token is cached at
     `<runtime dir>/op-session` (mode 0600, `<user uuid>\n<token>\n`) and
     passed to later op calls as `OP_SESSION_<user uuid>`; a token op rejects
     is deleted.
- Values only travel through pipes and child environments: never argv, logs
  or error messages. Errors name refs, never values.
- Commands:
  - `dots sec run <profile> -- cmd [args...]`: runs cmd with the `[env]`
    values added to its environment; exits with cmd's exit code (127 if not
    found, 128+n if killed by signal n).
  - `dots sec env <profile>`: prints `export NAME='value'` lines (sorted,
    single-quoted) for `eval "$(dots sec env <profile>)"`; refuses when stdout
    is a terminal.
  - `dots sec ssh-add [<profile>]` (default profile `ssh`): pipes each `[ssh]
    keys` value to `ssh-add -` on `$SSH_AUTH_SOCK`. On macOS, when the
    1Password agent socket
    (`~/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock`)
    exists, it says it isn't needed and exits 0.
  - `dots sec read [--reveal] [-n] <ref>`: prints one value (`-n`: no final
    newline); refuses a terminal without `--reveal`.
  - `dots sec status`: where the next read's secrets would come from, then
    each unlock method (1Password here, the relay, the password), without
    unlocking anything (no secret read, no Touch ID, no password); exit 1
    when none works.

## Relay (`dots relay`)

- Runs on the laptop. `dots relay` serves in the foreground on the tailnet
  IPv4 from `tailscale ip -4` only, port from `[relay] addr` in
  `<private_dir>/dot.toml` (default 7419). It refuses to start unless
  `tailscale status --json` says `BackendState` is `Running`, or if this
  machine is a tagged node. The Tailscale CLI is `tailscale` on PATH, else
  `/Applications/Tailscale.app/Contents/MacOS/Tailscale` on macOS.
- Each request: `tailscale whois --json <remote ip>` (cached per IP for a
  minute). Served only when the caller's `UserProfile.LoginName` equals this
  machine's own login (`.Self.UserID` → `.User[id].LoginName` in `tailscale
  status --json`) and the caller node has no tags (tagged throwaway boxes get
  403). No per-machine policy.
- `POST /read`, body `{"refs": ["op://..."]}` (at most 50 refs, body at most
  64 KiB, unknown fields rejected, refs checked as in Secrets) → 200
  `{"values": {"<ref>": "<value>"}}`, read with one local `op inject` (Touch
  ID); reads are serialized so the laptop asks once at a time. Errors are
  `{"error": "..."}` with 400, 403, 405, 413 or 502. `GET /health` → `ok`.
- The log (stderr; `~/Library/Logs/dots-relay.log` under launchd) holds only
  time, caller login and host, ref names and outcome.
- `dots relay install [--force] [--dry-run]` (macOS): writes
  `~/Library/LaunchAgents/com.github.grindlemire.dots-relay.plist` running
  `<abs path to dots> relay` with RunAtLoad, KeepAlive and a PATH that finds
  `op`, then `launchctl bootstrap gui/$UID <plist>`. A differing existing
  plist is replaced only with `--force`. `dots relay uninstall [--force]
  [--dry-run]` boots it out and removes the plist (only dots' own without
  `--force`). `dots relay status`: address, whether `/health` answers, the
  launchd state and the last log lines.
- Deferred: the menu-bar icon (status, pause) from the design. It needs cgo,
  which would complicate cross-compiled releases.

## Leak check and placement (`dots check`)

- Which repo: the cwd's git toplevel (or, for a worktree, its main clone)
  compared with `public_dir` / `private_dir`, symlinks resolved; `--repo`
  overrides. Modes: `--staged` (default), `--range A..B` (`git diff A..B`;
  templates are checked as of B), `--all` (every tracked or untracked,
  non-ignored file in the working tree; for audits). Exit 1 when any check
  fails, 2 for usage errors (including "can't tell which repo").
- Leak check: added lines and added paths in the public repo's staged changes
  (or a revision range in CI) against `<private_dir>/denylist` (one extended
  regex per line, case-insensitive, `#` comments). Missing denylist: skipped
  with a note. Each hit prints file, line, the matching term and the line
  (cut at 200 characters). The report has one group per check (Leaks,
  Secrets, Placement), a fix under each group's hits, and one summary line.
- Secret scan: gitleaks when installed, otherwise built-in patterns (private
  key blocks, AWS, GitHub, Slack, Anthropic, OpenAI and Stripe keys, JWTs,
  high-entropy `password = "..."`-style assignments). Both repos. A line
  containing `dots:allow-secret` is skipped. Findings print redacted.
- Placement: under `home/`, names follow chezmoi conventions and templates
  parse; outside `home/`, files sit only in allowed top-level folders
  (public: `dot`, `skills`, `writing`, `scripts`, `hooks`, `docs`, `.github`,
  `completions`, `test`, `vscode`, `zed`, `ghostty/config`,
  `claude/statusline.sh`, plus top-level `AGENTS.md`, `CLAUDE.md`, `README.md`,
  `.chezmoiroot`, `.gitignore`, `.goreleaser.yaml`; private: `profiles`,
  `docs`, plus `denylist`, `repos.conf`, `dot.toml`, `AGENTS.md`, `CLAUDE.md`, `README.md`,
  `.chezmoiroot` and the paths its `dot.toml` allows); no target is managed by
  both sources.
  - The private repo's other paths are listed in its own `dot.toml`, so
    the public program never names them:
    `[check]` / `allow = ["path/", "file", ...]` (a path allows itself and
    everything below it).
  - Names: `encrypted_` is refused (secrets never go in git, encrypted or
    not); attribute prefixes left in a target name (wrong order, or not valid
    for that kind of entry) are reported; dot files other than `.keep` and
    `.gitkeep` and unknown `.chezmoi*` names are reported.
  - Templates: with chezmoi on PATH they are rendered with `chezmoi
    execute-template` against a copy of `home/` at the checked revision and
    a fake HOME, after rendering `.chezmoi.<fmt>.tmpl` with `--init
    --promptBool gui=false --promptString profile=full --promptString
    signing_key=`. Without chezmoi, and for `.chezmoitemplates/` partials and
    templates that call password-manager, network or command functions
    (`onepassword*`, `output`, `gitHub*`, ...), they are only parsed. With
    `-v` the report says which.
  - Overlap: files, symlinks and `create_`/`modify_`/`remove_` targets of
    both `home/` trees (this repo as checked, the other repo's working tree).
    Reported: the same target in both (except `modify_` in both, which
    compose), a file in one where the other has a directory, and a target
    inside the other repo's `exact_` directory. Shared parent directories are
    fine. `.chezmoiignore` is not consulted, so a target is claimed on every
    OS. In staged and range modes only overlaps involving changed files are
    reported. Other repo not cloned: skipped with a note.
- `hooks/pre-commit` runs `dots check --staged` when `dots` is on PATH and
  `dots version` answers `dots <version>`, and falls back to the shell leak
  check otherwise.
