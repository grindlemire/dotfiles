# dotfiles

My dev environment for macOS and Linux: zsh, git, SSH, dev tools through mise,
and Claude Code config and skills. `dots` (in `dot/`) sets up a machine from
this repo with chezmoi; a private repo adds what can't be public.

Changing something? [AGENTS.md](AGENTS.md) says where each thing goes and how
a change lands.

## Set up a machine

Until dots has a release, build it from a clone (needs git and Go):

```bash
git clone https://gitstack.sh/grindlemire/dotfiles.git ~/dotfiles
cd ~/dotfiles/dot && go install ./cmd/dots   # into ~/go/bin
```

Then pick one:

```bash
dots init                 # this repo, then the private one if you have access
dots init --no-private    # this repo only
dots init --profile corp  # a work laptop: shell and git behaviour only
```

`dots init` installs chezmoi and mise, asks a few questions once (desktop or
headless, git name and email, an SSH signing key), links the config and
installs the tools. Running it again changes nothing that's already right, and
it never overwrites a file it didn't create.

The corp profile installs nothing: it links the zsh files and
`~/.config/git/config` (aliases, functions, prompt and git behaviour, no
identity). Work-only shell config goes in `~/.config/zsh/local.zsh`, which is
never tracked.

## Day to day

| Command | Does |
|---|---|
| `dots update` | pull both repos, apply them, install anything new |
| `dots doctor` | what's broken, signed out or behind (`-v` for every check) |
| `dots status` | what isn't committed or applied yet |
| `dots upgrade` | move tools on `latest` to their newest release |
| `dots add <path>` | start managing a file, in the public or private repo |
| `dots sec run <profile> -- <cmd>` | run a command with secrets from 1Password |

`dots --help` lists the rest.

## What's where

| Path | What |
|---|---|
| `home/` | the chezmoi source, mirroring `$HOME` |
| `home/dot_config/zsh/` | shell config by topic: aliases, git and worktree helpers, prompt, ... |
| `home/dot_config/mise/conf.d/` | dev tools: `10-dotfiles.toml` everywhere, `15-linux.toml` on Linux, `20-extras.toml` where you said yes to extras |
| `home/.chezmoidata/` | system packages, Claude plugins and MCP servers, disabled skills |
| `home/run_onchange_after_*` | setup steps: packages, tools, macOS settings, Claude |
| `skills/` | Claude Code and Codex skills, linked into `~/.claude/skills` and `~/.agents/skills` |
| `writing/` | writing voice pack, linked to `~/.config/writing` |
| `claude/statusline.sh` | Claude Code status line: project, branch, stack or PR, model, context, limits |
| `scripts/` | small CLIs on `PATH` (`repos`, `gtest`, `gpr`, `scratch-rm`, ...) |
| `completions/` | zsh completions |
| `dot/` | the `dots` program ([README](dot/README.md), [CONTRACT](dot/CONTRACT.md)) |
| `test/` | container tests for `dots init` on fresh Arch and Ubuntu |

## Shell highlights

- `c [query]`: jump to a repo under `~/code` (fzf when ambiguous)
- `wt`: git worktrees in `<repo>/.worktrees` (`wt c <branch>`, `wt d`, `wt l`,
  `wt p`); gitignored files such as `.env` are linked in from the main
  worktree, minus build output and anything in `.wtignore`
- `gprune [--dry]`, `glog`, `gpull`/`gpush`, `grelease [-push] [patch|minor|major]`
- `cc`: Claude Code in auto mode (`cc -s` for prompts)
- docker (`dssh`, `dlog`, `dcup`, ...), `venv3`, `extract`, `killport`, `myip`
- vi mode with emacs `^R`/`^A`/`^E`, shared history, prefix search on ↑/↓
