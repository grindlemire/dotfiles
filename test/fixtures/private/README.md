# Test private source

A stand-in for the private dotfiles repo, used by `test/run.sh` and safe to
publish: every name in it is made up. It fills each include point the public
source owns, with one small thing each, so the container tests can see that
both sources meet:

| File | Include point |
|---|---|
| `home/dot_config/git/private.gitconfig` | `[include]` in `~/.config/git/config` |
| `home/private_dot_ssh/private_config.d/acme.conf` | `Include ~/.ssh/config.d/*.conf` |
| `home/dot_config/zsh/private.zsh` | sourced by `~/.zshrc` |
| `home/dot_config/mise/conf.d/50-private.toml` | mise `conf.d/` |
| `home/dot_claude/modify_settings.json` | the private half of `~/.claude/settings.json` |

`denylist` and `profiles/example.toml` show the shape of those files; the
tests don't read secrets.
