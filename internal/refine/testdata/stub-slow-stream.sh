#!/bin/sh
# Writes two stream-json events and a line on stderr, then hangs so the run
# times out.
cat > /dev/null
echo "warming up" >&2
echo '{"type":"assistant","note":"tool_use Read"}'
echo '{"type":"assistant","note":"tool_use Grep"}'
sleep 60
