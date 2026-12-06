# Aliases and small everyday helpers.

alias la='ls -a'    # hidden
alias ll='ls -lh'   # long
alias lt='ls -lth'  # long, newest first
alias lla='ls -lha' # long and hidden
alias less='less -R'
alias emacs='emacs -nw'
alias cap='ret=$?'
alias check='[ $ret == 0 ] && true || false'

# ls colors: GNU ls takes --color, BSD ls takes -G
if ls --color &>/dev/null; then
    alias ls='ls --color=tty'
else
    alias ls='ls -G'
fi

# lc [dir]: count lines of Go and templ code, skipping generated files
lc() {
    local target="${1:-.}"
    find "$target" -type f \( \( -name '*.go' -a ! -name '*.sql.go' -a ! -name '*_templ.go' \) -o -name '*.templ' \) -print0 | xargs -0 wc -l
}

# godir: jump to the root of all code
alias godir='cd ~/code'

# c [query]: jump to a repo under ~/code/<bucket>/<repo>. An exact repo name
# (c dotfiles) or bucket/repo (c personal/dotfiles) goes straight there;
# anything else opens fzf filtered to the query, auto-picking a lone match.
c() {
    local root=$HOME/code dir
    local -a exact
    if [[ -n $1 ]]; then
        [[ $1 == */* && -d $root/$1 ]] && { cd "$root/$1"; return; }
        exact=($root/*/$1(/N))
        (( ${#exact} == 1 )) && { cd "$exact[1]"; return; }
    fi
    if (( ! $+commands[fzf] )); then
        echo "c: no exact match for '$1', and fzf isn't installed to pick one" >&2
        return 1
    fi
    # No cd inside $(...): chpwd hooks (the OSC 7 one) would print into the capture
    dir=$(ls -d "$root"/*/*/ 2>/dev/null | sed "s|^$root/||; s|/\$||" | fzf --select-1 --exit-0 --query="$*") && cd "$root/$dir"
}

# myip: this machine's local IP address
myip() {
    if [[ $OSTYPE == darwin* ]]; then
        ifconfig en0 | sed -En 's/127.0.0.1//;s/.*inet (addr:)?(([0-9]*\.){3}[0-9]*).*/\2/p'
    else
        # source address of the default route; a route lookup, sends nothing
        ip -4 route get 1.1.1.1 | sed -En 's/.* src ([0-9.]+).*/\1/p'
    fi
}

# psgrep <pattern>: search running processes
psgrep() {
    ps aux | grep -v grep | grep -i -e VSZ -e "$@"
}

# killport <port>: kill whatever listens on a TCP port
killport() {
    if [ -z "$1" ]; then
        echo "usage: killport <port>"
        return 1
    fi
    if (( $+commands[lsof] )); then
        lsof -ti tcp:"$1" | xargs kill -9 2>/dev/null
    elif (( $+commands[ss] )); then
        local pid=$(ss -lptn "sport = :$1" | grep -oP 'pid=\K[0-9]+' | head -1)
        if [ -n "$pid" ]; then
            kill -9 "$pid"
        else
            echo "No process found on port $1"
            return 1
        fi
    else
        echo "Neither lsof nor ss available"
        return 1
    fi
}

# extract <archive>: unpack any common archive format
extract() {
    if [ -z "$1" ]; then
        echo "usage: extract <archive>"
        return 1
    fi
    if [ -f "$1" ]; then
        case "$1" in
            (*.tar.bz2) tar xjf "$1" ;;
            (*.tar.gz) tar xzf "$1" ;;
            (*.bz2) bunzip2 -k "$1" ;;
            (*.rar) unrar x "$1" ;;
            (*.gz) gunzip -k "$1" ;;
            (*.tar) tar xf "$1" ;;
            (*.tbz2) tar xjf "$1" ;;
            (*.tgz) tar xzf "$1" ;;
            (*.zip) unzip "$1" ;;
            (*.Z) gzip -dk "$1" ;;
            (*.7z) 7z x "$1" ;;
            (*.tar.xz) tar xf "$1" ;;
            (*.xz) xz -dk "$1" ;;
            (*) echo "'$1' cannot be extracted via extract()" ;;
        esac
    else
        echo "'$1' is not a valid file"
        return 1
    fi
}

# to_gif <video>: turn a screen recording into a gif next to it
to_gif() {
    if (( ! $+commands[ffmpeg] )); then
        echo "to_gif: ffmpeg isn't installed" >&2
        return 1
    fi
    local FNAME="$(basename "$1" .mov)"
    local cmd="ffmpeg -i $1 \
        -vf \"fps=12,scale=1280:-1:flags=lanczos,split[s0][s1];[s0]palettegen[p];[s1][p]paletteuse\" \
        -loop 0 ${FNAME}.gif"
    echo -e "${Green} Running Cmd:\n    ${cmd}${Color_Off}\n"
    eval "$cmd"
}
