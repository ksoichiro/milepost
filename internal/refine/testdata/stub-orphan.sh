#!/bin/sh
# Succeeds but leaves a child behind that has closed the output pipes.
sleep 60 >/dev/null 2>&1 &
echo $! > "$STUB_DIR/pid"
cat "$(dirname "$0")/success.json"
