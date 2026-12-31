#!/usr/bin/env bash
# Start or stop a throwaway, seeded milepost server so an agent can drive a change
# it made (browser, curl or the CLI) before reporting it done.
#
# Usage: scripts/verify-server.sh start   (after `make build`; prints the URL)
#        scripts/verify-server.sh stop
#
# The setup mirrors web/e2e/global-setup.ts: its own data directory, an empty
# XDG_CONFIG_HOME, the stub claude, and the demo seed. State lives in
# web/test-results/verify/ (git-ignored), so one worktree has one server and
# `stop` needs no arguments. Never points at the production data.
set -euo pipefail

cd "$(dirname "$0")/.."
ROOT="$(pwd)"
STATE="$ROOT/web/test-results/verify"

# An agent session carries the URL and the token of the server that runs it.
# Neither the server nor the seed may use them: this server does not know that
# token and answers 401. Same list as previewEnv in internal/preview/start.go.
unset MILEPOST_URL MILEPOST_TOKEN MILEPOST_TOKEN_FILE "${!MILEPOST_AGENT_@}"

stop() {
  if [ -f "$STATE/pid" ]; then
    kill "$(cat "$STATE/pid")" 2>/dev/null || true
  fi
  if [ -f "$STATE/dir" ]; then
    rm -rf "$(cat "$STATE/dir")"
  fi
  rm -rf "$STATE"
}

start() {
  if [ -f "$STATE/pid" ] && kill -0 "$(cat "$STATE/pid")" 2>/dev/null; then
    echo "verify-server: already running at $(cat "$STATE/url"), run stop first" >&2
    exit 1
  fi
  if [ ! -x bin/milepost ]; then
    echo "verify-server: bin/milepost not found, run 'make build' first" >&2
    exit 1
  fi
  rm -rf "$STATE"
  mkdir -p "$STATE"

  local dir port url
  dir="$(mktemp -d "${TMPDIR:-/tmp}/milepost-verify.XXXXXX")"
  echo "$dir" >"$STATE/dir"
  mkdir "$dir/config" "$dir/demo-repo"

  # Agent sessions branch from a scratch repository with one commit.
  echo "# Demo repository" >"$dir/demo-repo/README.md"
  git -C "$dir/demo-repo" init -q -b main
  git -C "$dir/demo-repo" add .
  git -C "$dir/demo-repo" -c user.name=milepost -c user.email=milepost@example.invalid \
    commit -q -m "Initial commit"

  # Ask the kernel for a free port, then release it for the server.
  port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')"
  url="http://127.0.0.1:$port"

  MILEPOST_LISTEN="127.0.0.1:$port" \
    MILEPOST_DATA_DIR="$dir" \
    XDG_CONFIG_HOME="$dir/config" \
    MILEPOST_REFINE_CLAUDE_PATH="$ROOT/web/e2e/stub-claude.sh" \
    MILEPOST_AGENT_STUB=1 \
    MILEPOST_AGENT_WORKTREE_DIR="$dir/worktrees" \
    MILEPOST_REPOS_DIR="$dir/repos" \
    bin/milepost server run </dev/null >"$STATE/server.log" 2>&1 &
  echo $! >"$STATE/pid"

  local i
  for i in $(seq 1 100); do
    if curl -fsS "$url/api/v1/health" >/dev/null 2>&1; then
      break
    fi
    if [ "$i" = 100 ]; then
      echo "verify-server: milepost did not become healthy:" >&2
      tail -20 "$STATE/server.log" >&2
      stop
      exit 1
    fi
    sleep 0.1
  done

  if ! XDG_CONFIG_HOME="$dir/config" DEMO_REPO_PATH="$dir/demo-repo" scripts/seed.sh "$url" >/dev/null; then
    echo "verify-server: seeding failed" >&2
    stop
    exit 1
  fi
  echo "$url" >"$STATE/url"
  echo "$url"
}

case "${1:-}" in
  start) start ;;
  stop) stop ;;
  *)
    echo "usage: $0 start|stop" >&2
    exit 2
    ;;
esac
