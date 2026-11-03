#!/bin/sh
# Stands in for codex exec. It records its arguments, stdin and directory,
# writes STUB_MESSAGE (default codex-message.json) to the -o file and exits 0.
# With STUB_FIXTURE set it prints that JSONL fixture and exits 1, like a failed
# codex, and writes no -o file.
echo "$@" > "$STUB_DIR/args.txt"
cat > "$STUB_DIR/stdin.txt"
pwd -P > "$STUB_DIR/pwd.txt"
out=""
schema=""
prev=""
for a in "$@"; do
	[ "$prev" = "-o" ] && out="$a"
	[ "$prev" = "--output-schema" ] && schema="$a"
	prev="$a"
done
[ -n "$schema" ] && cp "$schema" "$STUB_DIR/schema.json"
if [ -n "$STUB_FIXTURE" ]; then
	cat "$(dirname "$0")/$STUB_FIXTURE"
	exit 1
fi
cat "$(dirname "$0")/${STUB_MESSAGE:-codex-message.json}" > "$out"
echo '{"type":"turn.completed","usage":{}}'
