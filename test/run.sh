#!/usr/bin/env bash
# Container tests for `dots init`: fresh Arch and Ubuntu boxes set up from this
# worktree (as the public remote) and test/fixtures/private (as the private
# remote), both copied into the container and committed there.
#
#   test/run.sh [arch|ubuntu|all]      default: all
#
# Cases:
#   full     dots init --yes --gui=false on a fresh box, then: links resolve,
#            zsh starts clean, git sees both includes, mise is installed and
#            reads both conf.d files, a second dots apply changes nothing,
#            dots doctor runs, dots behind --quiet is silent.
#   partial  a box with a real ~/.zshrc and ~/.gitconfig already there: init
#            leaves both alone and reports the skip. (Ubuntu, or Arch when
#            only Arch is asked for.)
#   corp     dots init --profile corp on Ubuntu with only git and zsh: links
#            the shell and git files, installs nothing, zsh starts clean.
#
# Full and partial run with DOTS_SKIP_TOOLS=1, so the run_ scripts skip system
# packages and `mise install` (every dev tool would take half an hour).
#
# Needs docker and go on the host and network from the containers (dots
# downloads chezmoi and mise from GitHub). The Arch image is amd64 only, so on
# an arm64 host it runs emulated.
#
# Env: DOT_TEST_KEEP=1 leaves the containers running for a look inside
# (docker ps --filter name=dots-test-); DOT_TEST_WORK=<dir> puts the built
# binaries there instead of a temp dir.
set -uo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
which=${1:-all}
case $which in
arch | ubuntu | all) ;;
-h | --help)
  sed -n '2,/^set -uo/p' "$0" | sed '$d; s/^# \{0,1\}//'
  exit 0
  ;;
*)
  echo "usage: test/run.sh [arch|ubuntu|all]" >&2
  exit 2
  ;;
esac

user=tester
home=/home/$user
# A plain PATH: dots must find what it installed without help from the test.
base_path=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

work=${DOT_TEST_WORK:-}
made_work=
if [ -z "$work" ]; then
  work=$(mktemp -d "${TMPDIR:-/tmp}/dots-test.XXXXXX")
  made_work=1
fi
mkdir -p "$work"

containers=()
failures=()
passes=0
skip_tools=

cleanup() {
  if [ "${DOT_TEST_KEEP:-}" = 1 ]; then
    [ ${#containers[@]} -gt 0 ] && echo "kept containers: ${containers[*]}"
  else
    for c in ${containers[@]+"${containers[@]}"}; do docker stop -t 1 "$c" >/dev/null 2>&1 || true; done
  fi
  # Only what this script made.
  for f in "$work"/dots-linux-*; do [ -f "$f" ] && rm -- "$f"; done
  [ -n "$made_work" ] && rmdir -- "$work" 2>/dev/null
  return 0
}
trap cleanup EXIT

group() { if [ -n "${GITHUB_ACTIONS:-}" ]; then echo "::group::$*"; else echo "== $*"; fi; }
endgroup() { if [ -n "${GITHUB_ACTIONS:-}" ]; then echo "::endgroup::"; fi; }
pass() {
  passes=$((passes + 1))
  echo "  ok    $*"
}
fail() {
  failures+=("$case_name: $*")
  echo "  FAIL  $*"
}
note() { echo "  note  $*"; }
indent() { sed 's/^/        | /'; }

host_arch() {
  case $(uname -m) in
  x86_64 | amd64) echo amd64 ;;
  arm64 | aarch64) echo arm64 ;;
  *)
    echo "unsupported host arch $(uname -m)" >&2
    exit 1
    ;;
  esac
}

# The official archlinux image has no arm64 build.
distro_arch() { if [ "$1" = arch ]; then echo amd64; else host_arch; fi; }

build_dots() { # arch
  local out=$work/dots-linux-$1
  [ -x "$out" ] && return 0 # already built in this run (cleanup removes it)
  if ! (cd "$root/dot" && CGO_ENABLED=0 GOOS=linux GOARCH=$1 go build -trimpath \
    -ldflags "-X main.version=test" -o "$out" ./cmd/dots); then
    echo "go build of dots for linux/$1 failed" >&2
    return 1
  fi
}

build_image() { # distro target tag
  local arch
  arch=$(distro_arch "$1")
  local args=(build --quiet --platform "linux/$arch" -t "$3" -f "$root/test/containers/$1.Dockerfile")
  [ -n "$2" ] && args+=(--target "$2")
  docker "${args[@]}" "$root/test/containers" >/dev/null
}

start() { # name image distro
  docker run -d --rm --name "$1" --platform "linux/$(distro_arch "$3")" "$2" >/dev/null || return 1
  containers+=("$1")
}

as_user() { # container cmd...
  local c=$1
  shift
  # GITHUB_TOKEN, when set (CI), passes through so downloads from GitHub stay
  # under the API rate limit. skip_tools=1 (full and partial) sets
  # DOTS_SKIP_TOOLS=1 for every command, so a second apply sees the same env.
  docker exec -u "$user" -w "$home" -e HOME="$home" -e USER="$user" -e PATH="$base_path" \
    ${GITHUB_TOKEN:+-e GITHUB_TOKEN} ${skip_tools:+-e DOTS_SKIP_TOOLS=1} "$c" "$@"
}
as_root() {
  local c=$1
  shift
  docker exec -u root "$c" "$@"
}
in_sh() { # container script: run a sh snippet as the user
  as_user "$1" sh -c "$2"
}

# The worktree as it is on disk (tracked and untracked, minus ignored files),
# so uncommitted changes are what gets tested.
public_tar() {
  local tarflags=()
  if tar --version 2>/dev/null | grep -q bsdtar; then
    tarflags=(--no-mac-metadata --no-xattrs)
  fi
  (
    cd "$root" || exit 1
    if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
      git ls-files -z -co --exclude-standard |
        while IFS= read -r -d '' f; do
          if [ -e "$f" ] || [ -L "$f" ]; then printf '%s\0' "$f"; fi
        done |
        COPYFILE_DISABLE=1 tar ${tarflags[@]+"${tarflags[@]}"} --null -T - -cf -
    else
      COPYFILE_DISABLE=1 tar ${tarflags[@]+"${tarflags[@]}"} --exclude=./.git --exclude=./dist -cf - .
    fi
  )
}

fixture_tar() {
  local tarflags=()
  if tar --version 2>/dev/null | grep -q bsdtar; then
    tarflags=(--no-mac-metadata --no-xattrs)
  fi
  COPYFILE_DISABLE=1 tar ${tarflags[@]+"${tarflags[@]}"} -C "$root/test/fixtures/private" -cf - .
}

# Install dots and the remotes in container $1 for distro $2; $3 = with-private.
seed() {
  local c=$1 arch
  arch=$(distro_arch "$2")
  docker cp "$work/dots-linux-$arch" "$c:/usr/local/bin/dots" >/dev/null &&
    as_root "$c" chmod 0755 /usr/local/bin/dots &&
    as_root "$c" sh -c "mkdir -p /srv/remotes/public /srv/remotes/private && chown -R $user /srv/remotes" &&
    public_tar | docker exec -i -u "$user" "$c" tar -C /srv/remotes/public -xf - || return 1
  local repos=public
  if [ "$3" = with-private ]; then
    fixture_tar | docker exec -i -u "$user" "$c" tar -C /srv/remotes/private -xf - || return 1
    repos="public private"
  fi
  in_sh "$c" "for r in $repos; do cd /srv/remotes/\$r && git init -q -b main && git add -A &&
    git -c user.name=dot-test -c user.email=dot-test@example.com commit -q -m 'test copy' || exit 1; done"
}

# Fails unless $2 resolves; with "link", it must also be a symlink into one of
# the repo clones.
check_target() { # container path [link]
  local c=$1 p=$2 kind=${3:-}
  if ! in_sh "$c" "test -e \"$p\""; then
    if in_sh "$c" "test -L \"$p\""; then
      fail "$p is a dangling symlink -> $(in_sh "$c" "readlink \"$p\"")"
    else
      fail "$p is missing"
    fi
    return
  fi
  if [ "$kind" = link ]; then
    local dest
    if ! in_sh "$c" "test -L \"$p\""; then
      fail "$p exists but isn't a symlink"
      return
    fi
    dest=$(in_sh "$c" "readlink -f \"$p\"")
    if in_sh "$c" "for r in ~/dotfiles ~/dotfiles-private; do
        [ -e \"\$r\" ] || continue; real=\$(readlink -f \"\$r\"); case \"$dest\" in \"\$real\"/*) exit 0;; esac; done; exit 1"; then
      pass "$p -> $dest"
    else
      fail "$p links outside the repo clones: $dest"
    fi
  else
    pass "$p exists"
  fi
}

check_no_dangling() {
  local out
  out=$(in_sh "$1" 'find ~ \( -path ~/.cache -o -path ~/.local/share/mise \) -prune -o -xtype l -print')
  if [ -z "$out" ]; then pass "no dangling symlinks in ~"; else
    fail "dangling symlinks in ~:"
    echo "$out" | indent
  fi
}

check_zsh_clean() {
  local err
  err=$(as_user "$1" zsh -i -c exit 2>&1 >/dev/null)
  if [ -z "$err" ]; then pass "zsh -i -c exit: stderr empty"; else
    fail "zsh -i -c exit wrote to stderr:"
    echo "$err" | head -40 | indent
  fi
}

# Sorted listing of ~ (type, mode, link target, content hash), minus caches
# and state that commands may refresh without changing the setup.
home_snapshot() {
  in_sh "$1" 'cd ~ && find . \( -path ./.cache -o -path ./.local/state -o -path ./.local/share/mise \
      -o -path ./dotfiles/.git -o -path ./dotfiles-private/.git -o -name "*.boltdb" \) -prune -o -print |
    LC_ALL=C sort | while IFS= read -r p; do
      if [ -L "$p" ]; then echo "$p l $(readlink "$p")"
      elif [ -d "$p" ]; then echo "$p d $(stat -c %a "$p")"
      else echo "$p f $(stat -c %a "$p") $(md5sum < "$p" | cut -c1-32)"; fi
    done'
}

find_tool() { # container name: where dots installed it
  in_sh "$1" "command -v $2 2>/dev/null ||
    find ~/.local ~/bin /usr/local/bin -maxdepth 5 -type f -name $2 -perm -u+x 2>/dev/null | head -n1"
}

run_init() { # container args... ; sets init_out and init_rc
  local c=$1
  shift
  init_out=$(as_user "$c" dots init "$@" 2>&1 </dev/null)
  init_rc=$?
  echo "  \$ ${skip_tools:+DOTS_SKIP_TOOLS=1 }dots init $*  (exit $init_rc)"
  echo "$init_out" | tail -n 80 | indent
}

case_full() { # distro
  local d=$1 c=dots-test-$1-full-$$
  case_name="$d full"
  skip_tools=1
  group "$case_name"
  start "$c" "dots-test-$d" "$d" || {
    fail "container didn't start"
    endgroup
    return
  }
  seed "$c" "$d" with-private || {
    fail "couldn't copy the repos into the container"
    endgroup
    return
  }

  run_init "$c" --yes --gui=false \
    --public-remote file:///srv/remotes/public --private-remote file:///srv/remotes/private
  if [ "$init_rc" -eq 0 ]; then pass "dots init exited 0"; else fail "dots init exited $init_rc"; fi

  # Public include points (plain files must be links; the rest may be templates).
  check_target "$c" "$home/.zshrc" link
  check_target "$c" "$home/.config/git/config" link
  check_target "$c" "$home/.config/git/ignore"
  check_target "$c" "$home/.config/git/identity"
  check_target "$c" "$home/.gitconfig"
  check_target "$c" "$home/.ssh/config"
  check_target "$c" "$home/.config/mise/conf.d/10-dotfiles.toml"
  local zshfiles
  zshfiles=$(in_sh "$c" 'ls ~/dotfiles/home/dot_config/zsh/ 2>/dev/null | grep "\.zsh$"')
  if [ -z "$zshfiles" ]; then fail "no zsh topic files in ~/dotfiles/home/dot_config/zsh"; fi
  for f in $zshfiles; do check_target "$c" "$home/.config/zsh/$f" link; done
  # Private include points, from the fixture.
  check_target "$c" "$home/.config/git/private.gitconfig" link
  check_target "$c" "$home/.ssh/config.d/acme.conf" link
  check_target "$c" "$home/.config/zsh/private.zsh" link
  check_target "$c" "$home/.config/mise/conf.d/50-private.toml" link
  check_no_dangling "$c"

  if in_sh "$c" 'grep -Eq "^[[:space:]]*Include[[:space:]].*config\.d/" ~/.ssh/config'; then
    pass "~/.ssh/config includes config.d"
  else fail "~/.ssh/config has no Include for ~/.ssh/config.d"; fi

  if in_sh "$c" 'test -f ~/.claude/settings.json && ! test -L ~/.claude/settings.json &&
      grep -q dot-test-private ~/.claude/settings.json'; then
    pass "~/.claude/settings.json is a real file with the private hook"
  else fail "~/.claude/settings.json missing, a symlink, or without the private fixture's hook"; fi

  check_zsh_clean "$c"
  local v
  v=$(as_user "$c" zsh -i -c 'print -r -- "${DOT_TEST_PRIVATE:-unset}"' 2>/dev/null | tail -n1)
  if [ "$v" = 1 ]; then pass "interactive zsh sourced private.zsh"; else fail "interactive zsh didn't source private.zsh (DOT_TEST_PRIVATE=$v)"; fi

  local inc
  inc=$(as_user "$c" git config --get-all include.path 2>&1)
  if grep -q 'config/git/identity$' <<<"$inc" && grep -q 'config/git/private\.gitconfig$' <<<"$inc"; then
    pass "git config includes identity and private.gitconfig"
  else
    fail "git config include.path doesn't list both ~/.config/git/identity and private.gitconfig:"
    echo "$inc" | indent
  fi
  v=$(as_user "$c" git config --get dottest.private 2>&1)
  if [ "$v" = fixture ]; then pass "git reads the private include (dottest.private=fixture)"; else fail "git didn't read private.gitconfig (dottest.private=$v)"; fi

  # Tools aren't installed (DOTS_SKIP_TOOLS=1), but mise is, and it reads
  # both conf.d files.
  if grep -Eq 'Tools +· not installing dev tools \(DOTS_SKIP_TOOLS=1\)' <<<"$init_out"; then
    pass "the mise script honoured DOTS_SKIP_TOOLS"
  else fail "the mise script didn't say it skipped for DOTS_SKIP_TOOLS"; fi
  local mise_bin out rc
  mise_bin=$(find_tool "$c" mise)
  if [ -z "$mise_bin" ]; then
    fail "can't find the mise dots installed (not on a plain PATH or under ~/.local, ~/bin)"
  else
    # Offline, so the check doesn't depend on version lookups; a config
    # that doesn't parse makes mise ls fail.
    out=$(as_user "$c" env MISE_OFFLINE=1 "$mise_bin" ls 2>&1 >/dev/null)
    rc=$?
    if [ "$rc" -eq 0 ]; then pass "mise ls parses the config"; else
      fail "mise ls exited $rc:"
      echo "$out" | head -20 | indent
    fi
    out=$(as_user "$c" env MISE_OFFLINE=1 "$mise_bin" config ls 2>&1)
    if grep -q 'conf\.d/10-dotfiles\.toml' <<<"$out" && grep -qE 'conf\.d/50-private\.toml[[:space:]]+jq$' <<<"$out"; then
      pass "mise reads 10-dotfiles.toml and the private fixture's 50-private.toml"
    else
      fail "mise config ls doesn't show both conf.d files (jq from the private one):"
      echo "$out" | cut -c1-160 | head -20 | indent
    fi
  fi

  # A second apply changes nothing.
  local before after
  before=$(home_snapshot "$c")
  out=$(as_user "$c" dots apply 2>&1 </dev/null)
  rc=$?
  after=$(home_snapshot "$c")
  echo "  \$ dots apply  (exit $rc)"
  echo "$out" | tail -n 40 | indent
  if [ "$rc" -eq 0 ]; then pass "second dots apply exited 0"; else fail "second dots apply exited $rc"; fi
  if grep -q "isn't from dots, so dots leaves it alone" <<<"$out"; then fail "second dots apply reported skips"; fi
  if [ "$before" = "$after" ]; then pass "second dots apply changed nothing in ~"; else
    fail "second dots apply changed files in ~:"
    diff <(echo "$before") <(echo "$after") | head -40 | indent
  fi
  local cz
  cz=$(find_tool "$c" chezmoi)
  if [ -z "$cz" ]; then
    fail "can't find the chezmoi dots installed (not on a plain PATH or under ~/.local, ~/bin)"
  else
    out=$(as_user "$c" "$cz" --source "$home/dotfiles" status --exclude=scripts 2>&1)
    if [ -z "$out" ]; then pass "chezmoi status (public) is clean"; else
      fail "chezmoi status (public) not clean:"
      echo "$out" | head -20 | indent
    fi
    out=$(as_user "$c" "$cz" --source "$home/dotfiles-private" \
      --config "$home/.config/chezmoi-private/chezmoi.toml" \
      --persistent-state "$home/.config/chezmoi-private/chezmoistate.boltdb" status --exclude=scripts 2>&1)
    if [ -z "$out" ]; then pass "chezmoi status (private) is clean"; else
      fail "chezmoi status (private) not clean:"
      echo "$out" | head -20 | indent
    fi
  fi

  # doctor: may report problems (no logins in a test box), must not crash.
  out=$(as_user "$c" dots doctor 2>&1 </dev/null)
  rc=$?
  echo "  \$ dots doctor  (exit $rc)"
  echo "$out" | tail -n 40 | indent
  if [ "$rc" -le 1 ] && [ -n "$out" ]; then pass "dots doctor ran"; else fail "dots doctor exited $rc with ${#out} bytes of output"; fi

  out=$(as_user "$c" dots behind --quiet 2>&1 </dev/null)
  rc=$?
  if [ "$rc" -eq 0 ] && [ -z "$out" ]; then pass "dots behind --quiet printed nothing"; else
    fail "dots behind --quiet exited $rc and printed:"
    echo "$out" | indent
  fi
  endgroup
}

case_partial() { # distro
  local d=$1 c=dots-test-$1-partial-$$
  case_name="$d partial"
  skip_tools=1
  group "$case_name"
  start "$c" "dots-test-$d" "$d" || {
    fail "container didn't start"
    endgroup
    return
  }
  seed "$c" "$d" with-private || {
    fail "couldn't copy the repos into the container"
    endgroup
    return
  }
  local zmark='# dot-test marker: a zshrc that was here first' gmark
  gmark=$(printf '[user]\n\tname = Marker Person\n# dot-test marker: a gitconfig that was here first')
  in_sh "$c" "printf '%s\n' '$zmark' > ~/.zshrc"
  docker exec -i -u "$user" -e HOME="$home" "$c" sh -c 'cat > ~/.gitconfig' <<<"$gmark"
  local zsum gsum
  zsum=$(in_sh "$c" 'md5sum < ~/.zshrc')
  gsum=$(in_sh "$c" 'md5sum < ~/.gitconfig')

  run_init "$c" --yes --gui=false \
    --public-remote file:///srv/remotes/public --private-remote file:///srv/remotes/private
  if [ "$init_rc" -eq 0 ]; then pass "dots init exited 0"; else fail "dots init exited $init_rc"; fi

  local f sum want
  for f in .zshrc .gitconfig; do
    if [ "$f" = .zshrc ]; then want=$zsum; else want=$gsum; fi
    sum=$(in_sh "$c" "test -f ~/$f && ! test -L ~/$f && md5sum < ~/$f")
    if [ "$sum" = "$want" ]; then pass "~/$f untouched"; else fail "~/$f was changed, replaced or removed"; fi
  done
  if grep -Eq "~/\.zshrc is already there and isn't from dots" <<<"$init_out"; then pass "init reported ~/.zshrc as skipped"; else
    fail "init didn't report ~/.zshrc as skipped (want '! ~/.zshrc is already there and isn't from dots ...')"
  fi
  # ~/.gitconfig is create_ in the public source: chezmoi leaves an existing
  # one alone without it being a conflict, so a skip line is optional.
  if grep -Eq "~/\.gitconfig is already there and isn't from dots" <<<"$init_out"; then pass "init reported ~/.gitconfig as skipped"; else
    note "init didn't mention ~/.gitconfig (fine: it's create_, so chezmoi leaves it alone anyway)"
  fi
  # The rest of the setup still went ahead.
  check_target "$c" "$home/.config/git/config" link
  check_target "$c" "$home/.config/zsh/private.zsh" link
  endgroup
}

case_corp() {
  local d=ubuntu c=dots-test-ubuntu-corp-$$
  case_name="ubuntu corp"
  skip_tools=
  group "$case_name"
  start "$c" dots-test-ubuntu-corp ubuntu || {
    fail "container didn't start"
    endgroup
    return
  }
  seed "$c" "$d" public-only || {
    fail "couldn't copy the repo into the container"
    endgroup
    return
  }

  run_init "$c" --profile corp --public-remote file:///srv/remotes/public
  if [ "$init_rc" -eq 0 ]; then pass "dots init --profile corp exited 0"; else fail "dots init --profile corp exited $init_rc"; fi

  check_target "$c" "$home/.zshrc" link
  check_target "$c" "$home/.config/git/config" link
  local zshfiles f
  zshfiles=$(in_sh "$c" 'ls ~/dotfiles/home/dot_config/zsh/ 2>/dev/null | grep "\.zsh$"')
  if [ -z "$zshfiles" ]; then fail "no zsh topic files in ~/dotfiles/home/dot_config/zsh"; fi
  for f in $zshfiles; do check_target "$c" "$home/.config/zsh/$f" link; done
  check_no_dangling "$c"

  local found
  found=$(in_sh "$c" 'for t in chezmoi mise; do command -v $t; done;
    find / -xdev \( -path /proc -o -path /sys -o -path /srv/remotes \) -prune -o \( -name chezmoi -o -name mise \) -type f -print 2>/dev/null')
  if [ -z "$found" ]; then pass "no chezmoi or mise anywhere"; else
    fail "corp installed tools it mustn't:"
    echo "$found" | indent
  fi
  if in_sh "$c" 'test -e ~/dotfiles-private || test -e ~/.config/chezmoi-private'; then
    fail "corp touched the private repo or its chezmoi config"
  else pass "no private repo or private chezmoi config"; fi
  check_zsh_clean "$c"
  endgroup
}

# --- main

command -v docker >/dev/null || {
  echo "docker not found" >&2
  exit 1
}
command -v go >/dev/null || {
  echo "go not found" >&2
  exit 1
}

distros=()
case $which in
arch) distros=(arch) ;;
ubuntu) distros=(ubuntu) ;;
all) distros=(arch ubuntu) ;;
esac

group "build"
for d in "${distros[@]}"; do
  a=$(distro_arch "$d")
  build_dots "$a" || exit 1
  echo "  built dots for linux/$a"
  build_image "$d" "" "dots-test-$d" || {
    echo "docker build of the $d image failed" >&2
    exit 1
  }
  echo "  built image dots-test-$d"
done
if [[ " ${distros[*]} " == *" ubuntu "* ]]; then
  build_image ubuntu corp dots-test-ubuntu-corp || {
    echo "docker build of the ubuntu corp image failed" >&2
    exit 1
  }
  echo "  built image dots-test-ubuntu-corp"
fi
endgroup

for d in "${distros[@]}"; do case_full "$d"; done
case_partial "${distros[${#distros[@]} - 1]}"
if [[ " ${distros[*]} " == *" ubuntu "* ]]; then case_corp; fi

echo
echo "$passes passed, ${#failures[@]} failed"
if [ ${#failures[@]} -gt 0 ]; then
  printf '  %s\n' "${failures[@]}"
  exit 1
fi
