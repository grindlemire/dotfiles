# Point SSH_AUTH_SOCK at the one fixed agent for this login, so every shell,
# tmux pane and sandboxed tool sees the same keys:
#   macOS: the 1Password SSH agent, when 1Password has it turned on
#   Linux: the systemd user ssh-agent at $XDG_RUNTIME_DIR/ssh-agent.socket
# If that socket doesn't exist, SSH_AUTH_SOCK is left as it was (for example
# an agent forwarded into an SSH session).
() {
    local sock
    if [[ $OSTYPE == darwin* ]]; then
        sock="$HOME/Library/Group Containers/2BUA8C4S2C.com.1password/t/agent.sock"
    elif [[ -n $XDG_RUNTIME_DIR ]]; then
        sock="$XDG_RUNTIME_DIR/ssh-agent.socket"
    fi
    [[ -n $sock && -S $sock ]] && export SSH_AUTH_SOCK=$sock
}
