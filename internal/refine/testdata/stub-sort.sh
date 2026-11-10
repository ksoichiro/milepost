#!/bin/sh
# Stands in for claude in the inbox sort tests: the read step and the sort
# step answer with their own structured output.
echo "$@" > "$STUB_DIR/args.txt"
cat > "$STUB_DIR/stdin.txt"
pwd -P > "$STUB_DIR/pwd.txt"
case "$*" in
*'"opened"'*)
  echo '{"type":"result","is_error":false,"result":"","structured_output":{"opened":true,"text":"Alice asks for a reply by Friday."}}'
  ;;
*)
  echo '{"type":"result","is_error":false,"result":"","structured_output":{"decision":"move","project":"AAA","candidates":[],"reason":"about AAA","title":"Reply to Alice","body":"Alice asks for a reply by Friday."}}'
  ;;
esac
