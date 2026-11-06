#!/bin/sh
echo "$@" > "$STUB_DIR/args.txt"
cat > "$STUB_DIR/stdin.txt"
cat "$(dirname "$0")/stream-success.jsonl"
