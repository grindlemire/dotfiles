# Tool activation, each only when the tool is installed.

# mise: puts the dev tools from ~/.config/mise (and each project's mise.toml)
# on PATH.
(( $+commands[mise] )) && eval "$(mise activate zsh)"

# bun completions
[[ -s $HOME/.bun/_bun ]] && source "$HOME/.bun/_bun"
