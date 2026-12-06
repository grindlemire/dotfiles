#!/usr/bin/env bash
# Set up a machine with this dev environment. Safe to re-run, and never
# destructive: each step checks before it changes anything, real files are
# never moved or overwritten, and only symlinks into this repo (or broken
# ones) are replaced. Anything in the way is reported as "skip:".
#
#   ./bootstrap.sh            run every step
#   ./bootstrap.sh -n         print what would change, change nothing
#   ./bootstrap.sh links ssh  run only the named steps
#
# Steps: packages links mise ssh git docker private
# Package installs are Arch/Omarchy only; on macOS that step is skipped.

set -euo pipefail

DOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DRY_RUN=0
STEPS=()
for arg in "$@"; do
  case "$arg" in
    -n | --dry-run) DRY_RUN=1 ;;
    packages | links | mise | ssh | git | docker | private) STEPS+=("$arg") ;;
    *) echo "usage: $0 [-n] [packages|links|mise|ssh|git|docker|private]..." >&2; exit 2 ;;
  esac
done
[ ${#STEPS[@]} -gt 0 ] || STEPS=(packages links mise ssh git docker private)

is_linux() { [[ $OSTYPE == linux* ]]; }
step() { printf '\n\033[0;32m==> %s\033[0m\n' "$*"; }
say() { if [ "$DRY_RUN" = 1 ]; then echo "(dry run) $*"; else echo "$*"; fi; }
act() { [ "$DRY_RUN" = 1 ] || "$@"; }

HOST="${HOSTNAME:-$(uname -n)}"
HOST="${HOST%%.*}"

# link SRC DEST: point DEST at SRC. Replaces DEST only if it is a symlink into
# this repo or a broken symlink; a real file or any other symlink is left alone.
link() {
  local src="$1" dest="$2" cur
  if [ -L "$dest" ]; then
    cur="$(readlink "$dest")"
    [ "$cur" = "$src" ] && return 0
    if [[ $cur != "$DOT"/* ]] && [ -e "$dest" ]; then
      say "skip: $dest links to $cur; remove it to link $src"
      return 0
    fi
    act rm "$dest"
  elif [ -e "$dest" ]; then
    say "skip: $dest exists; move it aside to link $src"
    return 0
  fi
  act mkdir -p "$(dirname "$dest")"
  act ln -s "$src" "$dest"
  say "linked: $dest -> $src"
}

###############################################################################
# packages: system tools from pacman and the AUR (yay)
###############################################################################
PACMAN_PKGS=(
  github-cli lazygit neovim fd fzf ripgrep jq wget tree httpie
  docker docker-compose docker-buildx
  golangci-lint sqlc sops age opentofu mkcert git-filter-repo postgresql-libs
  gopls delve staticcheck
)
AUR_PKGS=(railwayapp-cli stripe-cli)

do_packages() {
  step "packages"
  if ! is_linux; then say "skip: not Linux (use brew on macOS)"; return; fi
  # Installing on top of an out-of-date system is a partial upgrade on Arch.
  local pending
  pending="$({ pacman -Qu 2>/dev/null || true; } | wc -l)"
  if [ "$pending" -gt 0 ]; then
    say "skip: $pending package updates pending; run 'sudo pacman -Syu' first, then './bootstrap.sh packages'"
    return 0
  fi
  local missing=() pkg
  for pkg in "${PACMAN_PKGS[@]}"; do pacman -Qq "$pkg" &>/dev/null || missing+=("$pkg"); done
  if [ ${#missing[@]} -gt 0 ]; then
    say "pacman: ${missing[*]}"
    act sudo pacman -S --needed "${missing[@]}"
  fi
  missing=()
  for pkg in "${AUR_PKGS[@]}"; do pacman -Qq "$pkg" &>/dev/null || missing+=("$pkg"); done
  if [ ${#missing[@]} -gt 0 ]; then
    say "aur: ${missing[*]}"
    act yay -S --needed "${missing[@]}"
  fi
}

###############################################################################
# links: shell, Claude Code skills and status line, writing pack
###############################################################################
do_links() {
  step "links"
  link "$DOT/zshrc.sh" "$HOME/.zshrc"
  # ghostty: on macOS use the repo config. On Omarchy, ghostty's config is
  # Omarchy's (it loads the current theme), so leave it alone.
  is_linux || link "$DOT/ghostty/config" "$HOME/.config/ghostty/config"
  local flag=()
  [ "$DRY_RUN" = 1 ] && flag=(--dry-run)
  "$DOT/skills/install.sh" ${flag[@]+"${flag[@]}"}
}

###############################################################################
# mise: language toolchains and global CLIs (Linux; the Mac uses nvm/brew)
###############################################################################
do_mise() {
  step "mise"
  if ! is_linux; then say "skip: not Linux"; return; fi
  link "$DOT/mise/config.toml" "$HOME/.config/mise/config.toml"
  say "mise install"
  act mise install --yes
}

###############################################################################
# ssh: this machine's own keys, never copied from another machine
###############################################################################
do_ssh() {
  step "ssh"
  if ! is_linux; then say "skip: not Linux (the Mac keeps its own keys)"; return; fi
  act mkdir -p "$HOME/.ssh"
  act chmod 700 "$HOME/.ssh"
  local key comment
  for key in id_ed25519 signing_ed25519; do
    [ -f "$HOME/.ssh/$key" ] && continue
    comment="$(whoami)@$HOST ${key%%_*}"
    say "new key: ~/.ssh/$key (ssh-keygen asks for a passphrase; Enter for none)"
    act ssh-keygen -t ed25519 -C "$comment" -f "$HOME/.ssh/$key"
  done
  if [ ! -f "$HOME/.ssh/config" ]; then
    say "write: ~/.ssh/config"
    [ "$DRY_RUN" = 1 ] || cat >"$HOME/.ssh/config" <<'EOF'
# No AddKeysToAgent: in a remote session SSH_AUTH_SOCK may be an agent
# forwarded from another machine, and this machine's keys should not go there.
Host github.com
    User git
    IdentityFile ~/.ssh/id_ed25519
EOF
    act chmod 600 "$HOME/.ssh/config"
  fi
}

###############################################################################
# git: SSH commit signing with this machine's key, and the GitHub CLI login
###############################################################################
do_git() {
  step "git"
  if ! is_linux; then say "skip: not Linux"; return; fi
  local signing="$HOME/.ssh/signing_ed25519.pub"
  if [ -z "$(git config --global user.email)" ]; then
    say "git config: identity grindlemire"
    act git config --global user.name grindlemire
    act git config --global user.email grindlemire@gmail.com
  fi
  if [ -n "$(git config --global user.signingkey)" ]; then
    say "git config: signing key already set, left as is"
  elif [ -f "$signing" ] || [ "$DRY_RUN" = 1 ]; then
    say "git config: ssh signing with $signing"
    act git config --global gpg.format ssh
    act git config --global user.signingkey "$signing"
    act git config --global commit.gpgsign true
    act git config --global tag.gpgsign true
  fi
  if ! gh auth status &>/dev/null; then
    if [ -t 0 ] && [ "$DRY_RUN" = 0 ]; then
      gh auth login --git-protocol ssh --skip-ssh-key --web --scopes admin:public_key,admin:ssh_signing_key
    else
      say "todo: gh auth login --git-protocol ssh --skip-ssh-key --web --scopes admin:public_key,admin:ssh_signing_key"
      return
    fi
  fi
  # Register this machine's keys with GitHub, once each. The API returns the
  # full key text, so a plain string match is enough.
  add_key "$HOME/.ssh/id_ed25519.pub" authentication user/keys "$HOST"
  add_key "$signing" signing user/ssh_signing_keys "$HOST signing"
}

# add_key PUBFILE TYPE API_PATH TITLE: add the key to GitHub unless it is there.
add_key() {
  local pub="$1" type="$2" path="$3" title="$4" body
  [ -f "$pub" ] || return 0
  body="$(awk '{print $2}' "$pub")"
  if gh api "$path" --jq '.[].key' 2>/dev/null | grep -qF "$body"; then return; fi
  say "github: add $type key $pub"
  act gh ssh-key add "$pub" --type "$type" --title "$title" ||
    echo "warn: could not add $pub to GitHub; add it at https://github.com/settings/keys" >&2
}

###############################################################################
# docker: daemon on at boot, this user allowed to use it
###############################################################################
do_docker() {
  step "docker"
  if ! is_linux; then say "skip: not Linux"; return; fi
  if ! systemctl is-enabled --quiet docker.service; then
    say "enable docker.service"
    act sudo systemctl enable --now docker.service
  fi
  if ! id -nG | grep -qw docker; then
    say "add $(whoami) to group docker (log out and back in to apply)"
    act sudo usermod -aG docker "$(whoami)"
  fi
}

###############################################################################
# private: config that stays out of this public repo lives in ~/dotfiles-private
###############################################################################
do_private() {
  step "private"
  if [ -x "$HOME/dotfiles-private/install.sh" ]; then
    local flag=()
    [ "$DRY_RUN" = 1 ] && flag=(--dry-run)
    "$HOME/dotfiles-private/install.sh" ${flag[@]+"${flag[@]}"}
  else
    say "skip: no ~/dotfiles-private/install.sh"
  fi
}

for s in "${STEPS[@]}"; do "do_$s"; done
