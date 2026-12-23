# Sourced by run-thresh.sh and thresh-deliver.sh, which `thresh init` writes beside it.

# checkout_top DIR prints the top of the git checkout DIR is in: the nearest
# directory at or above DIR with a .git, which is a directory in a clone and a
# file in a worktree. So a worktree inside this repository is a checkout of its
# own. DIR is an absolute path, as Claude Code gives a hook's cwd, and need not
# still exist. It prints nothing where DIR is in no checkout, or is relative.
checkout_top() {
  local d=$1
  case $d in /*) ;; *) return 0 ;; esac
  while [ -n "$d" ] && [ ! -e "$d/.git" ]; do d=${d%/*}; done
  printf '%s' "$d"
}

# same_repo A B succeeds where the checkouts A and B are of one repository:
# worktrees that share a git directory.
same_repo() {
  local a b
  a=$(git -C "$1" rev-parse --path-format=absolute --git-common-dir 2>/dev/null) &&
    b=$(git -C "$2" rev-parse --path-format=absolute --git-common-dir 2>/dev/null) &&
    [ "$a" -ef "$b" ]
}

# hand_off TOP HOOK INPUT returns where TOP is the checkout of HOOK, the hook
# Claude Code ran, so HOOK checks it. Otherwise it hands INPUT, Claude Code's
# input to HOOK, to TOP's own hook of HOOK's name, and exits with its status:
# each checkout is checked by its own hooks, with its own thresh and seams, all
# of one commit. Only a worktree of HOOK's repository is handed input; any
# other checkout goes unchecked, so a session never runs a hook or thresh that
# another repository's checkout has. A checkout with no such hook, as one from
# before its setup, goes unchecked too. A hook that was itself handed INPUT
# returns, so input changes hands once at most.
hand_off() {
  local hooks own
  case $2 in */*) hooks=${2%/*} ;; *) hooks=. ;; esac
  [ "$1" -ef "$hooks/../.." ] && return 0
  same_repo "$1" "$hooks/../.." || exit 0
  [ -z "${THRESH_HANDED_OFF:-}" ] || return 0
  own="$1/.thresh/hooks/${2##*/}"
  [ -f "$own" ] || exit 0
  THRESH_HANDED_OFF=1 exec bash "$own" < <(printf '%s' "$3")
}
