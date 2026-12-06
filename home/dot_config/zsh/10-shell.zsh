# Shell options, history, key bindings and completion.

# Emacs bindings first for ^R, ^A and ^E; vi mode below keeps those three.
set -o emacs

# in-place delete
bindkey '^[[3~' delete-char

# history, shared across sessions
HISTFILE=$HOME/.zhistory
HISTSIZE=50000
SAVEHIST=50000
setopt SHARE_HISTORY
history() { builtin history 1 }

# up/down search history for what's already typed
autoload -U up-line-or-beginning-search
autoload -U down-line-or-beginning-search
zle -N up-line-or-beginning-search
zle -N down-line-or-beginning-search
bindkey "^[[A" up-line-or-beginning-search # Up
bindkey "^[[B" down-line-or-beginning-search # Down

# completion, including this repo's completions/ folder
[[ -d ${DOTFILES:-$HOME/dotfiles}/completions ]] && fpath=(${DOTFILES:-$HOME/dotfiles}/completions $fpath)
autoload -U compinit && compinit
zstyle ':completion:*' menu select

# batch rename
autoload -U zmv

# extended globbing, but don't error on no match
setopt EXTENDED_GLOB
unsetopt NOMATCH

# vi mode, with an underline cursor in command mode and a bar in insert mode
bindkey -v
bindkey "^R" history-incremental-search-backward
bindkey "^E" end-of-line
bindkey "^A" beginning-of-line
function zle-keymap-select zle-line-init zle-line-finish {
    case $KEYMAP in
        vicmd)      echo -ne "\e[4 q";; # underline cursor for command mode
        viins|main) echo -ne "\e[5 q";; # bar cursor
    esac
    zle reset-prompt
    zle -R
}
zle -N zle-line-init
zle -N zle-line-finish
zle -N zle-keymap-select
