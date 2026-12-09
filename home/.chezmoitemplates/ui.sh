# ui.sh: how the setup scripts print, in the layout dots prints
# (dot/internal/ui): a short label, one mark per line, a fix under a problem.
#
#   Packages  ✓ installed ttyd, jq
#             ✗ couldn't install ghostty
#               <brew's output>
#               fix: brew install --cask ghostty
#
# Each run_onchange_ script includes this file with chezmoi's template action
# naming "ui.sh". The private repo has an identical copy (a chezmoi source
# can't include the other source's templates): the two must stay identical,
# so change both together. chezmoi reads this file as a template, so it must
# never contain two opening braces in a row.

# Color only on a terminal, and never with NO_COLOR set or TERM=dumb.
if [ -t 1 ] && [ -z "${NO_COLOR:-}" ] && [ "${TERM:-}" != dumb ]; then
  ui_color=1
else
  ui_color=0
fi
ui_label=""
ui_quiet_output=""

# ui_paint <code> <text>: text in an ANSI color when color is on.
ui_paint() {
  if [ "$ui_color" = 1 ] && [ -n "$2" ]; then
    printf '\033[%sm%s\033[0m' "$1" "$2"
  else
    printf '%s' "$2"
  fi
}

# ui_group <label>: starts a group; its label prints on the next line only.
ui_group() { ui_label=$1; }

# ui_mark <color> <mark> <text...>: a marked line without its newline.
ui_mark() {
  local code=$1 mark=$2 label
  shift 2
  label=$(printf '%-9s' "$ui_label")
  if [ -n "$ui_label" ]; then label=$(ui_paint 1 "$label"); fi
  ui_label=""
  printf '  %s %s %s' "$label" "$(ui_paint "$code" "$mark")" "$*"
}

ui_ok() { ui_mark 32 '✓' "$@"; echo; }   # done, or fine
ui_warn() { ui_mark 33 '!' "$@"; echo; } # needs a look
ui_fail() { ui_mark 31 '✗' "$@"; echo; } # broken
ui_skip() { ui_mark 2 '·' "$@"; echo; }  # skipped, or nothing needed

# ui_detail <text...>: an unmarked line under the text of the line above.
ui_detail() { printf '  %9s   %s\n' "" "$*"; }

# ui_fix <command...>: the command that fixes the line above.
ui_fix() { ui_detail "$(ui_paint 2 fix:) $*"; }

# ui_ask <question>: asks on the terminal with [Y/n]; Enter is yes. Returns 0
# for yes (and without asking when DOT_YES=1), 1 for no or no answer, and 2,
# printing nothing, when stdin isn't a terminal: the script then says what it
# skipped and marks itself to run again.
ui_ask() {
  [ "${DOT_YES:-}" = 1 ] && return 0
  [ -t 0 ] || return 2
  local reply
  ui_mark 36 '?' "$1 [Y/n] "
  if ! read -r reply; then
    echo
    return 1
  fi
  [[ -z $reply || $reply == [yY]* ]]
}

# ui_quiet <command...>: runs the command with its output (stdout and stderr)
# captured, and no stdin, so tools print nothing unless they fail. Returns the
# command's status; after a failure, ui_output prints what it said. With no
# temporary file to capture into, the command runs with its output shown.
ui_quiet() {
  local log rc=0
  ui_quiet_output=""
  if ! log=$(mktemp "${TMPDIR:-/tmp}/dots.XXXXXX" 2>/dev/null); then
    "$@" </dev/null
    return
  fi
  "$@" >"$log" 2>&1 </dev/null || rc=$?
  if [ $rc != 0 ]; then ui_quiet_output=$(cat -- "$log"); fi
  rm -- "$log"
  return $rc
}

# ui_output: the last failed ui_quiet command's output, under the text of the
# line above. Of a line redrawn with carriage returns (a progress bar), only
# the last state shows.
ui_output() {
  [ -n "$ui_quiet_output" ] || return 0
  printf '%s\n' "$ui_quiet_output" | awk '{ sub(/.*\r/, ""); print "              " $0 }'
}

# ui_list <max> <item...>: the items joined with commas, naming at most max
# and counting the rest ("a, b and 3 more"). ui_join <item...> names them all.
ui_list() {
  local max=$1 out="" n=0 item
  shift
  for item in "$@"; do
    if [ $n -eq "$max" ]; then
      out+=" and $(($# - max)) more"
      break
    fi
    if [ $n -gt 0 ]; then out+=", "; fi
    out+=$item
    n=$((n + 1))
  done
  printf '%s' "$out"
}
ui_join() { ui_list $# "$@"; }

# ui_count <n> <noun>: "1 tool", "2 tools".
ui_count() {
  if [ "$1" = 1 ]; then printf '1 %s' "$2"; else printf '%s %ss' "$1" "$2"; fi
}
