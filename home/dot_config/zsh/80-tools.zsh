# Tool activation, each only when the tool is installed.

# mise: puts the dev tools from ~/.config/mise (and each project's mise.toml)
# on PATH.
(( $+commands[mise] )) && eval "$(mise activate zsh)"

# EDITOR: the first of vim, nvim, vi this machine has (Omarchy has nvim but
# no vim). After mise, which may be what provides nvim. ~/.config/zsh/local.zsh
# can override it.
for _e in vim nvim vi; do
    if (( $+commands[$_e] )); then export EDITOR=$_e; break; fi
done
unset _e

# bun completions
[[ -s $HOME/.bun/_bun ]] && source "$HOME/.bun/_bun"
