#!/bin/sh
echo "$@" > "$STUB_DIR/args.txt"
cat > "$STUB_DIR/stdin.txt"
pwd -P > "$STUB_DIR/pwd.txt"
printf '%s\n' '{"structured_output":{"difficulty":"simple"}}'
