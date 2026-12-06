#!/bin/sh
# Stands in for `claude -p` in the end-to-end flows. The prompt arrives on
# stdin, as with the real binary. The sleep keeps the run visible long enough
# for the progress indicator to be asserted.
input=$(cat)
sleep 1
case "$input" in
*STUB-FAIL*)
  echo "stub failure" >&2
  exit 1
  ;;
*"You sort a task from the inbox"*)
  cat <<'JSON'
{"type":"result","subtype":"success","is_error":false,"result":"{}","structured_output":{"decision":"move","project":"TOYS","candidates":[],"reason":"It is about the toys.","title":"Sorted toy request","body":"Someone asks for a new toy.\n\nSource: the inbox note."}}
JSON
  exit 0
  ;;
*"You turn a condition that a person wrote"*)
  # The AI search's translate step: part of the condition becomes the filter.
  cat <<'JSON'
{"type":"result","subtype":"success","is_error":false,"result":"{}","structured_output":{"query":"priority:P0","complete":false,"remainder":"about the boss"}}
JSON
  exit 0
  ;;
*"You help a person find the tasks"*)
  # The AI search's judge step: MOD-1 is the seeded boss arena task.
  cat <<'JSON'
{"type":"result","subtype":"success","is_error":false,"result":"{}","structured_output":{"matches":[{"id":"MOD-1","reason":"It reworks the boss arena."}]}}
JSON
  exit 0
  ;;
esac
cat <<'JSON'
{"type":"result","subtype":"success","is_error":false,"result":"{}","structured_output":{"title":"Crash when entering the time dimension","body":"The game crashes when the player enters the time dimension.\n\n**[TBD: Minecraft version]**\n\n**[TBD: Store data in SQLite (recommended) or JSON]**"}}
JSON
