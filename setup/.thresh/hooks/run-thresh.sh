#!/usr/bin/env bash
# Thresh's Claude Code Stop hook, which `thresh init` writes into .thresh/hooks/
# and wires in .claude/settings.json. At the end of a turn it taps the shoulder
# about seams the working tree touched. Its systemMessage reaches the human only;
# thresh-deliver.sh is what tells the agent. It notifies, and never gates.
#
# It checks the git checkout the session works in, which may be a worktree of
# this hook's repository, by that checkout's own run-thresh.sh, which it hands
# its input to where it isn't that file. A checkout of another repository goes
# unchecked, and so does one whose .thresh/ has no hooks, as one from before
# its setup. The checkout's own hook runs thresh by its .thresh/thresh, the
# thresh its .thresh/go.mod names, so the hook, thresh and the seams are all of
# one commit. It needs Go and jq.
set -uo pipefail
case ${BASH_SOURCE[0]} in */*) HERE=${BASH_SOURCE[0]%/*} ;; *) HERE=. ;; esac
. "$HERE/checkout.sh"

if ! command -v jq >/dev/null; then
  printf '%s\n' '{"systemMessage": "⚠️ thresh: the hooks in .thresh/hooks need jq, which is not on PATH."}'
  exit 0
fi
say() { jq -n --arg msg "$1" '{systemMessage: $msg}'; }

IFS= read -r -d '' INPUT
IFS=$'\x1f' read -r ACTIVE CWD SESSION TRANSCRIPT < <(jq -r \
  '[.stop_hook_active // false, .cwd // "", .session_id // "", .transcript_path // ""] | map(tostring) | join("\u001f")' <<<"$INPUT")

# Never participate in continuation loops.
[ "$ACTIVE" = "true" ] && exit 0

# A checkout without .thresh/ declares no seams.
TOP=$(checkout_top "$CWD")
[ -n "$TOP" ] && [ -d "$TOP/.thresh" ] || exit 0
hand_off "$TOP" "${BASH_SOURCE[0]}" "$INPUT"

ERRFILE=$(mktemp)
trap 'rm -f "$ERRFILE"' EXIT
OUT=$("$TOP/.thresh/thresh" check --repo "$TOP" --session "$SESSION" --transcript "$TRANSCRIPT" 2>"$ERRFILE")
RC=$?
ERR=$(<"$ERRFILE")

if [ "$RC" -ne 0 ]; then
  # Do not vanish on error (e.g. an invalid seam, or a thresh that can't be
  # built): surface it, and still never gate.
  say "⚠️ thresh could not run (signals suppressed):"$'\n'"$ERR"
  exit 0
fi

# Surface only when there are actual signals, or a warning (e.g. the tap log
# couldn't be written); stay silent otherwise.
MSG=""
[[ "$OUT" == *"## Thresh"* ]] && MSG="$OUT"
[ -n "$ERR" ] && MSG="${MSG:+$MSG$'\n'}⚠️ $ERR"
[ -n "$MSG" ] && say "$MSG"
exit 0
