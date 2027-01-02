#!/usr/bin/env bash
# Fail when the scripts referenced by the built index.html exceed the gzipped
# budget. Lazy chunks are not referenced there, so only the entry set counts.
# Usage: scripts/check-bundle-size.sh [DIST_DIR] [LIMIT_BYTES]
set -euo pipefail

cd "$(dirname "$0")/.."
dist="${1:-internal/webui/dist}"
# Measured 195399 bytes on 2027-01-02. Keep the limit near the measured size
# (at most about 5% headroom) so growth shows up. Lower it when the entry set
# shrinks, never raise it to make a build pass.
limit="${2:-200000}"

if [ ! -f "$dist/index.html" ]; then
  echo "check-bundle-size: $dist/index.html not found, run 'make web' first" >&2
  exit 1
fi

total=0
# Matches src="/assets/x.js" and href="/assets/x.js" (modulepreload) alike.
files="$(grep -oE '(src|href)="[^"]+\.js"' "$dist/index.html" | sed -E 's/^[a-z]+="//; s/"$//' | sort -u)"
for ref in $files; do
  path="$dist/${ref#/}"
  size="$(gzip -c "$path" | wc -c | tr -d ' ')"
  echo "$ref: $size bytes gzipped"
  total=$((total + size))
done

echo "total: $total bytes gzipped (limit $limit)"
if [ "$total" -gt "$limit" ]; then
  echo "check-bundle-size: over budget" >&2
  exit 1
fi
