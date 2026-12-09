# dotfiles

The public half of a two-repo dev setup for macOS and Linux (Omarchy). `dots`
(the Go program in `dot/`) applies this repo and the private one
(`~/dotfiles-private`) as two chezmoi sources. Anyone can read this repo, and
its git history is permanent.

Read before you change:

- `dot/CONTRACT.md` before changing `dots`, or anything it reads: include
  points, data keys, setup scripts, the corp file list.
- `~/dotfiles-private/AGENTS.md` before putting anything in the private repo.

## Placement: decide first

Check in order; the first match wins.

1. **Secret** (tokens, API keys, passwords, private keys, login state): in
   neither repo. It lives in 1Password and reaches commands through
   `dots sec run <profile> -- <cmd>`; the private repo holds the profile.
2. **Private**: anything that identifies something not public: clients and
   employers (current and past), work identity, private hosts, IPs, ports,
   machine names, tailnet details, unreleased projects and tools, other
   people's non-public tools, and any rule or permission naming one of these.
3. **Public** (this repo): everything else. Using a technology (Tailscale,
   1Password, Omarchy) is public; a specific setup of it may not be.

**Unsure means private.** Promoting later is easy; un-publishing isn't. Use
made-up names (`acme`, `box1`, `example.com`) in examples, tests and comments.

## Making a change

1. Find the file in "Where things go", or run `dots add <path>` for a file
   neither repo manages yet.
2. Edit it here. Plain files are symlinked into `$HOME`, so editing either
   copy edits the repo; `.tmpl` files are rendered copies, so edit the source.
3. `dots apply --dry-run`, then `dots apply`; `dots doctor` ends with
   "everything ok".
4. If `dot/` changed: `cd dot && go vet ./... && go test ./...`. If init or
   apply behaviour changed, also `test/run.sh` (fresh Arch and Ubuntu boxes in
   Docker).
5. Commit and land through GitStack: `gs` is the only write path (the gitstack
   skill has the commands). The pre-commit hook runs `dots check` (leak check
   against the private denylist, secret scan, placement): fix every hit.

The change is done when it has landed and `dots doctor` is clean.

## Where things go

| To add | Put it in |
|---|---|
| A shell alias, function or setting | `home/dot_config/zsh/NN-<topic>.zsh` (loaded in name order) |
| A dev tool: runtime, CLI, npm/go/pipx global | mise: `home/dot_config/mise/conf.d/10-dotfiles.toml`; `15-linux.toml` for Linux only; `20-extras.toml` for tools only some machines want |
| A GUI app, service or native library | `home/.chezmoidata/packages.yaml` (brew and pacman) |
| A macOS default | `home/run_onchange_after_30-macos.sh.tmpl` |
| Git behaviour | `home/dot_config/git/config` |
| Personal git identity or signing | `home/dot_config/git/identity.tmpl` |
| A Claude Code setting | `home/dot_claude/modify_settings.json` |
| A Claude plugin, marketplace or MCP server | `home/.chezmoidata/claude.yaml` |
| A skill | `skills/<name>/`, plus `symlink_<name>.tmpl` in both `home/dot_claude/skills/` and `home/dot_agents/skills/` (copy any existing entry: the file name picks the skill) |
| A small CLI on `PATH` | `scripts/` |
| A zsh completion | `completions/` |
| A new setup step | `home/run_onchange_after_NN-<name>.sh.tmpl` (see Setup scripts) |
| A difference between machines | `home/.chezmoiignore` or a template, keyed on `os`, `gui`, `omarchy` or `profile` |

The private repo fills include points this repo owns:
`~/.config/git/private.gitconfig`, `~/.ssh/config.d/*.conf`,
`~/.config/zsh/private.zsh`, `~/.config/mise/conf.d/50-private.toml` and its
own `modify_settings.json`. Each target belongs to exactly one repo.

## Rules

- **Non-destructive.** Everything that runs on a machine leaves alone any file
  it didn't create, unless the user passes `--force`. Setup on a half-set-up
  machine must be safe: check first, add only what's missing.
- **Corp-safe shell and git.** Corp laptops link the zsh files and
  `~/.config/git/config` with no chezmoi, mise or other tools. Guard every tool
  with `(( $+commands[x] ))`, branch on `$OSTYPE` at run time, and use `$HOME`
  paths.
- **Machines differ by data keys**, never hostnames (only the private repo may
  branch on `.machine`). One file per target, not a folder per machine.
- **Tool versions**: runtimes on a major or minor line, CLIs on `latest`, an
  exact pin only with a comment saying why. Check a new name with
  `mise registry <tool>` or `mise ls-remote <backend:tool>`.
- **System packages** are only for what mise can't install: apps, services,
  native libraries.
- **Claude settings.json is merged, never linked.** `modify_settings.json`
  sets only public keys and adds to lists without removing entries. A server
  that needs secrets names `secrets: <profile>`, never a value.
- **CONTRACT.md changes in the same review** as anything that depends on it.

## Setup scripts

`home/run_onchange_after_NN-<name>.sh.tmpl` runs on `dots apply` when its
rendered content changes, so render a hash of whatever should rerun it into a
comment. Each one:

- includes the output helper with `{{ template "ui.sh" . }}` and prints only
  through it (the private repo has an identical copy; change both together);
- asks `[Y/n]` before installing, through `ui_ask`, and without a terminal
  says what it skipped and leaves a retry marker;
- runs a tool through `ui_quiet`, so its output shows only on failure;
- gets a short name for people in `stepNames` in `dot/internal/apply/apply.go`.

## Output

Everything `dots` and the setup scripts print has one style (Go:
`dot/internal/ui`; shell: `home/.chezmoitemplates/ui.sh`):

```
  Setup     ✓ config, tools, both repos clean and up to date
  Tools     ! gh isn't installed
              fix: dots apply

  1 to look at, everything else ok
```

- A short label, then one mark per line: `✓` done or fine, `!` needs a look,
  `✗` broken, `·` skipped or nothing needed, `?` a question.
- Quiet by default: a group where everything is fine is one line; `-v` shows
  every check.
- A problem says what's wrong in plain words, and the line under it is
  `fix: <the exact command>`.
- Plain words only: no chezmoi, refs, exit statuses or socket paths in the
  text. Output from brew, mise, git and the like shows only when a step fails.
- `[Y/n]` for installs and setup; `[y/N]` when yes replaces, deletes or
  publishes something.
- One summary line at the end.
