# Prompt: [user@host] [project] [branch], green after success, red after a
# failure. In a worktree the project is the repo and the branch shows wt:.

rawbranch() {
    (( $+commands[git] )) || return
    local branch=$(git branch 2>/dev/null | grep \* | awk -F '\\* ' '{$0=$2}1')
    [[ -z "$branch" ]] && return
    printf "%s" "$branch"
}

gbranch() {
    local branch=$(rawbranch)
    [[ -z "$branch" ]] && return
    if [[ "$PWD" == *"/.worktrees/"* ]]; then
        printf "wt:%s" "$branch"
    else
        printf "%s" "$branch"
    fi
}

gproject() {
    if [[ "$PWD" == *"/.worktrees/"* ]]; then
        # the directory that holds .worktrees
        printf "%s" "${${PWD%%/.worktrees/*}:t}"
    else
        printf "%s" "${PWD##*/}"
    fi
}

setopt PROMPT_SUBST
PROMPT='%(?^%F{green}[%n@%m] [$(gproject)] [$(gbranch)]%f^%F{red}[%n@%m] [$(gproject)] [$(gbranch)]%f)$ '

# Tell the terminal the working directory (OSC 7), so new tabs and splits
# open in the same place.
update_terminal_cwd() {
    local PWD_URL="file://$HOSTNAME${PWD// /%20}"
    printf '\e]7;%s\a' "$PWD_URL"
}
autoload -U add-zsh-hook
add-zsh-hook precmd update_terminal_cwd
add-zsh-hook preexec update_terminal_cwd
add-zsh-hook chpwd update_terminal_cwd
