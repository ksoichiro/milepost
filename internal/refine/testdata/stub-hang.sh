#!/bin/sh
sleep 60 &
echo $! > "$STUB_DIR/pid"
wait
