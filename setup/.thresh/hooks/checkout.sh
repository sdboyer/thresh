# Sourced by run-thresh.sh and thresh-deliver.sh, which `thresh init` writes beside it.

# checkout_top DIR prints the top of the git checkout DIR is in: the nearest
# directory at or above DIR with a .git, which is a directory in a clone and a
# file in a worktree. So a worktree inside this repository is a checkout of its
# own. It prints nothing where DIR is in no checkout.
checkout_top() {
  local d=$1
  while [ -n "$d" ] && [ ! -e "$d/.git" ]; do d=${d%/*}; done
  printf '%s' "$d"
}
