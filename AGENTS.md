# dotfiles

Public half of a two-repo dev setup, applied by `dots` (in `dot/`) through
chezmoi in symlink mode. A private repo is the second chezmoi source. Anyone
can read this repo, and git history is permanent.

## Placement: decide before you write

Check in order; the first match wins.

1. **Secret** (tokens, API keys, passwords, private keys, login state): in
   neither repo. It lives in 1Password and reaches commands through
   `dots sec run <profile> -- cmd`.
2. **Private**: anything that identifies something not public: clients and
   employers (current and past), work identity, private hosts, IPs, ports,
   machine names, tailnet specifics, unreleased projects and tools, other
   people's non-public tools, and any rule or permission naming one of these.
3. **Public** (this repo): everything else. Using a technology (Tailscale,
   1Password, Omarchy) is public; a specific setup of it may not be.

**Unsure means private.** Promoting later is easy; un-publishing isn't. Use
made-up names (`acme`, `box1`, `example.com`) in examples, tests and comments.

## Layout

- `home/`: the chezmoi source (`.chezmoiroot`). It mirrors `$HOME` and holds
  nothing else. Plain files land as symlinks into this repo, so editing the
  file in `$HOME` edits the repo; `.tmpl` files are rendered copies.
- `home/.chezmoidata/`: package lists, Claude plugins and MCP servers, skills.
- `home/.chezmoiignore`: what each machine skips, by `os`, `gui`, `omarchy`
  and `profile`. Machine differences live here and in templates, never in
  duplicate folders, and never keyed on hostnames.
- Content edited live sits in topic folders (`skills/`, `writing/`,
  `claude/`, `ghostty/`) and `home/` links to it with `symlink_*.tmpl`
  entries that use the `repo-link` or `skill-link` template.
- `dot/`: the Go program `dots`; `CONTRACT.md` there is the interface
  between it and `home/` (include points, data keys, the corp file list).
  Change it in the same review as anything that depends on it.

The private repo fills include points this repo owns: `~/.config/git/private.gitconfig`,
`~/.ssh/config.d/*.conf`, `~/.config/zsh/private.zsh`,
`~/.config/mise/conf.d/50-private.toml`, and its own `modify_settings.json`.
A target belongs to exactly one repo.

## Changing things

1. Edit the repo, or run `dots add <path>` for a file that's new to both repos.
2. `dots apply` (`--dry-run` first when unsure).
3. Commit: the pre-commit hook runs `dots check` (leak check against the
   private denylist, secret scan, placement). Fix every hit; never skip it.
4. Land it through a GitStack review.

Everything that runs on a machine is **non-destructive**: it never overwrites,
deletes or moves a file it didn't create unless the user passes `--force`.
Running setup on a half-set-up machine must be safe. Scripts check first and
add only what's missing.

## Output

Everything `dots` and the setup scripts print follows one style (Go:
`dot/internal/ui`; scripts: `home/.chezmoitemplates/ui.sh`, and its copy in
the private repo):

```
  Setup     ✓ config, tools, both repos clean and up to date
  Tools     ! gh isn't installed
              fix: dots apply

  1 to look at, everything else ok
```

- A short label, then one mark per line: `✓` done or fine, `!` needs a look,
  `✗` broken, `·` skipped or nothing needed, `?` a question.
- Quiet by default: a group where everything is fine is one line; `-v`
  prints every check.
- A problem says what's wrong in plain words, and the line under it is
  `fix: <the exact command>`.
- No tool internals in the text (chezmoi, refs, exit statuses, socket
  paths). Output from brew, mise, git and the like is shown only when the
  step fails.
- Questions: `[Y/n]` for installs and setup; `[y/N]` when yes replaces,
  deletes or publishes something.
- One summary line at the end.

## Where things go

- **Shell**: `home/dot_config/zsh/NN-<topic>.zsh`, loaded in name order by
  `home/dot_zshrc`. These are plain files that corp laptops link without
  chezmoi, mise or any of the tools: guard each tool with
  `(( $+commands[x] ))`, branch on `$OSTYPE` at run time, use `$HOME` paths.
- **Git**: behaviour in `home/dot_config/git/config` (plain, corp-safe);
  identity and signing in `identity.tmpl`; per-org identities in the private
  repo's `orgs.gitconfig`, included last. `~/.gitconfig` is left to tools;
  `dots doctor` warns when it overrides a managed setting, and checks each
  org's identity is the one git uses in that org's repos.
- **Dev tools** (runtimes, CLIs, npm/go/pipx globals): mise, in
  `home/dot_config/mise/conf.d/10-dotfiles.toml`, or `20-extras.toml` for a
  tool only some machines want (security testing, niche SDKs). Runtimes on a major/minor
  line, CLIs on `latest`, exact pins only with a comment saying why. Verify a
  new name with `mise registry <tool>` or `mise ls-remote <backend:tool>`.
- **System packages** (GUI apps, services, native libraries only):
  `home/.chezmoidata/packages.yaml`.
- **macOS-only setup**: `home/run_onchange_after_30-macos.sh.tmpl`.
- **A new skill**: add `skills/<name>/`, then copy any
  `home/dot_claude/skills/symlink_*.tmpl` to `symlink_<name>.tmpl` there and
  in `home/dot_agents/skills/` (the content is the same for every skill; the
  file name picks the skill). To stop installing one, list it under
  `skills.disabled` in `home/.chezmoidata/skills.yaml`.

## Claude Code config

- `CLAUDE.md` and `keybindings.json` live in `home/dot_claude/`;
  `statusline.sh` links to `claude/statusline.sh`.
- `settings.json` is never linked. `home/dot_claude/modify_settings.json`
  sets only public keys (statusLine, attribution, permission rules, sandbox,
  enabledPlugins) and merges lists without removing entries. Keys Claude
  writes itself, `hooks` (private repo) and `autoMode` are left alone.
- Plugins, marketplaces and MCP servers: `home/.chezmoidata/claude.yaml`;
  `run_onchange_after_40-claude.sh` adds what's missing. A server that needs
  secrets sets `secrets: <profile>` and never holds a value.
