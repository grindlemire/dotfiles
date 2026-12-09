# dotfiles

My dev environment: zsh, git, SSH, dev tools through mise, Claude Code
config and skills, on macOS and Linux. `dots` (in `dot/`) sets up a machine
from this repo with chezmoi; a private repo adds what can't be public.
Rules for changing anything are in [AGENTS.md](AGENTS.md).

## Start

```bash
dots init                 # this repo, then the private one if you have access
dots init --no-private    # this repo only
dots init --profile corp  # a work laptop: shell and git behaviour only
```

`dots init` installs chezmoi and mise, asks a few questions once (desktop or
headless, git name and email, an SSH signing key), links the config and
installs the tools. Re-running it, or `dots apply`, changes nothing that's
already right, and never overwrites a file it didn't create.

The corp profile installs nothing: it links the zsh files and
`~/.config/git/config` (aliases, functions, prompt, git behaviour, no
identity). Put work-only shell config in `~/.config/zsh/local.zsh`, which is
never tracked.

Day to day: `dots update` (pull and apply), `dots upgrade` (newer tool
versions), `dots doctor` (what's broken or behind).

## What's where

| Path | What |
|---|---|
| `home/` | chezmoi source, mirroring `$HOME` |
| `home/dot_config/zsh/` | shell config by topic (aliases, git and worktree helpers, prompt, ...) |
| `home/dot_config/mise/conf.d/10-dotfiles.toml` | every dev tool every machine gets |
| `home/dot_config/mise/conf.d/15-linux.toml` | tools only Linux machines get |
| `home/dot_config/mise/conf.d/20-extras.toml` | tools only machines that answered yes to "extras" get |
| `home/.chezmoidata/` | system packages, Claude plugins and MCP servers |
| `skills/` | Claude Code and Codex skills, linked into `~/.claude/skills` and `~/.agents/skills` |
| `writing/` | writing voice pack, linked to `~/.config/writing` |
| `claude/statusline.sh` | Claude Code status line: project, branch, GitStack stack or PR; model, context, limits |
| `scripts/` | small CLIs on `PATH` (`repos`, `gtest`, `gpr`, `scratch-rm`, ...) |
| `completions/` | zsh completions |
| `dot/` | the `dots` program |

## Shell highlights

- `c [query]`: jump to a repo under `~/code` (fzf when ambiguous)
- `wt`: git worktrees in `<repo>/.worktrees` (`wt c <branch>`, `wt d`, `wt l`,
  `wt p`); gitignored files such as `.env` are symlinked in from the main
  worktree, minus build output and anything in `.wtignore`
- `gprune [--dry]`, `glog`, `gpull`/`gpush`, `grelease [-push] [patch|minor|major]`
- `cc`: Claude Code in auto mode (`cc -s` for prompts)
- docker (`dssh`, `dlog`, `dcup`, ...), `venv3`, `extract`, `killport`, `myip`
- vi mode with emacs `^R`/`^A`/`^E`, shared history, prefix search on ↑/↓

## Legacy

`zshrc.sh`, `zprofile.sh`, `macbook.sh`, `docker.sh`, `virtualenv.sh`,
`worktree.sh`, `bootstrap.sh`, `mise/config.toml`, `skills/install.sh` and
`scripts/ensure-ssh-agent` are the old setup, used by machines not yet on `dots`.
They stay unchanged until every machine has moved, then go away.
