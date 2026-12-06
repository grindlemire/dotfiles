# PATH and environment. Directories that may not exist yet (~/go/bin before
# the first go install) are added anyway; typeset -U drops duplicates and
# keeps the first one, so later lines win.
typeset -U path

export EDITOR='vim'
export GOPATH=$HOME/go
# go install puts binaries here on every machine. Without it, mise points
# GOBIN at the active Go version's folder, which isn't on PATH and is thrown
# away on a Go upgrade (mise.toml also sets go.set_gobin = false).
export GOBIN=$GOPATH/bin

path=(~/Apps/bin ${DOTFILES:-$HOME/dotfiles}/scripts $path)
if [[ $OSTYPE == darwin* ]]; then
    [[ -d "/Applications/Visual Studio Code.app" ]] &&
        path+=("/Applications/Visual Studio Code.app/Contents/Resources/app/bin")
    [[ -d /opt/homebrew/bin ]] && path=(/opt/homebrew/bin $path)
    [[ -d ~/Library/Python/3.9/bin ]] && path=(~/Library/Python/3.9/bin $path)
    export HOMEBREW_AUTO_UPDATE_SECS=2629746
fi
path=($HOME/.local/bin $path)
path=(/usr/local/go/bin $GOPATH/bin /usr/local/bin $path)

# uv's installer leaves an env file that puts its tools on PATH
[[ -f $HOME/.local/bin/env ]] && . "$HOME/.local/bin/env"
[[ -d $HOME/.antigravity/antigravity/bin ]] && path=($HOME/.antigravity/antigravity/bin $path)
# bun installs its global tools here
export BUN_INSTALL="$HOME/.bun"
[[ -d $BUN_INSTALL/bin ]] && path=($BUN_INSTALL/bin $path)

# Colors for the helper functions' messages
Red="\033[0;31m"
Green='\033[0;32m'
Color_Off='\033[0m'
