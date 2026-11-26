#!/bin/sh
# Model-check every docs/tla/*.cfg with TLC (see docs/tla/README.md).
#
# tla2tools.jar is not on Maven Central, so it is fetched from the GitHub
# release into bin/ (gitignored) and checked against a pinned SHA-256. To
# upgrade, change both values together.
set -eu

VERSION=1.7.4
SHA256=936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88
ROOT=$(cd "$(dirname "$0")/.." && pwd)
JAR="$ROOT/bin/tla2tools-$VERSION.jar"

sum() { shasum -a 256 "$1" | cut -d' ' -f1; }

if [ ! -f "$JAR" ]; then
	mkdir -p "$ROOT/bin"
	tmp=$(mktemp "$ROOT/bin/tla2tools.XXXXXX")
	curl -fsSL -o "$tmp" "https://github.com/tlaplus/tlaplus/releases/download/v$VERSION/tla2tools.jar"
	if [ "$(sum "$tmp")" != "$SHA256" ]; then
		rm -f "$tmp"
		echo "tla2tools.jar $VERSION does not match the pinned SHA-256" >&2
		exit 1
	fi
	mv "$tmp" "$JAR"
fi
[ "$(sum "$JAR")" = "$SHA256" ] || { echo "$JAR does not match the pinned SHA-256" >&2; exit 1; }

mkdir -p "$ROOT/bin"
meta=$(mktemp -d "$ROOT/bin/tlc.XXXXXX")
trap 'rm -rf "$meta"' EXIT
cd "$ROOT/docs/tla"
for cfg in *.cfg; do
	name=${cfg%.cfg}
	# Specs with several configs are named <Module><Variant>.cfg; the module is
	# the longest .tla name that prefixes the config.
	module=
	for tla in *.tla; do
		m=${tla%.tla}
		case $name in "$m"*) [ ${#m} -gt ${#module} ] && module=$m ;; esac
	done
	[ -n "$module" ] || { echo "$cfg has no matching .tla" >&2; exit 1; }
	echo "== $cfg ($module.tla)"
	# One worker keeps the exploration order, and so a counterexample, stable.
	# java.io.tmpdir: TLC writes the standard modules it reads to it.
	java -Djava.io.tmpdir="$meta" -XX:+UseParallelGC -cp "$JAR" tlc2.TLC \
		-workers 1 -cleanup -metadir "$meta/$name" -config "$cfg" "$module.tla"
done
