#!/bin/sh
# Succeeds but leaves a child behind that still holds the output pipes open.
sleep 60 &
echo $! > "$STUB_DIR/pid"
cat "$(dirname "$0")/success.json"
