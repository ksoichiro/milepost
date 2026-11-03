#!/bin/sh
# Stands in for claude during CheckModel tests. With STUB_FIXTURE set it
# prints that fixture and exits 1, like a failed claude.
echo "$@" > "$STUB_DIR/args.txt"
pwd > "$STUB_DIR/pwd.txt"
cat > "$STUB_DIR/stdin.txt"
if [ -n "$STUB_FIXTURE" ]; then
	cat "$(dirname "$0")/$STUB_FIXTURE"
	exit 1
fi
echo '{"is_error":false,"result":"OK"}'
