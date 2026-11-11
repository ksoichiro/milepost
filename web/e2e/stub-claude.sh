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
esac
cat <<'JSON'
{"type":"result","subtype":"success","is_error":false,"result":"{}","structured_output":{"title":"Crash when entering the time dimension","body":"The game crashes when the player enters the time dimension.\n\n**[TBD: Minecraft version]**\n\n**[TBD: Store data in SQLite (recommended) or JSON]**"}}
JSON
