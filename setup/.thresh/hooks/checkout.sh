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

# hand_off TOP HOOK INPUT hands INPUT, Claude Code's input to the hook HOOK,
# to the checkout TOP's own hook of HOOK's name, and exits with its status,
# where that is another file: each checkout is checked by its own hooks, with
# its own thresh and seams, all of one commit. It exits quietly where TOP has
# no such hook, as a checkout from before its setup, and returns where HOOK is
# TOP's own, or was itself handed INPUT, so input changes hands once at most.
hand_off() {
  local own="$1/.thresh/hooks/${2##*/}"
  if [ -n "${THRESH_HANDED_OFF:-}" ] || [ "$own" -ef "$2" ]; then
    return 0
  fi
  [ -x "$own" ] || exit 0
  THRESH_HANDED_OFF=1 exec "$own" < <(printf '%s' "$3")
}
