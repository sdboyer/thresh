#!/usr/bin/env bash
# Thresh's agent-facing Claude Code hook, which `thresh init` writes into
# .thresh/hooks/ and wires in .claude/settings.json, to run after an edit
# (PostToolUse) and before each prompt (UserPromptSubmit). The Stop hook's
# systemMessage reaches only the human; this delivers taps to the agent as
# context, each with its ID, so the agent that crossed a seam hears about it and
# can later record whether it helped (`.thresh/thresh verdict`). Each tap is
# delivered to a session once, and again only if its message changes. It
# notifies, and never gates.
#
# PostToolUse tells the agent mid-turn, while it can still change course;
# UserPromptSubmit catches what edits made through other tools (Bash) crossed.
# It finds the checkout, hands its input to the checkout's own
# thresh-deliver.sh, and runs thresh, as run-thresh.sh does.
set -uo pipefail
case ${BASH_SOURCE[0]} in */*) HERE=${BASH_SOURCE[0]%/*} ;; *) HERE=. ;; esac
. "$HERE/checkout.sh"

# A missing jq and a failed run are surfaced by the Stop hook at the end of the
# turn; repeating them after every edit would only be noise.
command -v jq >/dev/null || exit 0

IFS= read -r -d '' INPUT
IFS=$'\x1f' read -r EVENT CWD SESSION TRANSCRIPT < <(jq -r \
  '[.hook_event_name // "", .cwd // "", .session_id // "", .transcript_path // ""] | map(tostring) | join("\u001f")' <<<"$INPUT")

[ -n "$SESSION" ] || exit 0

TOP=$(checkout_top "$CWD")
[ -n "$TOP" ] && [ -d "$TOP/.thresh" ] || exit 0
hand_off "$TOP" "${BASH_SOURCE[0]}" "$INPUT"

OUT=$("$TOP/.thresh/thresh" check --repo "$TOP" --session "$SESSION" --transcript "$TRANSCRIPT" --new 2>/dev/null) || exit 0

[ -n "$OUT" ] || exit 0
jq -n --arg ev "$EVENT" --arg ctx "$OUT" \
  '{hookSpecificOutput: {hookEventName: $ev, additionalContext: $ctx}}'
exit 0
