#!/usr/bin/env bash
# Installs, updates and rolls back the milepost server on a Linux VPS over ssh, and
# sets up its off-site backup.
# Run it through the make targets (install-vps, deploy-vps, rollback-vps and so
# on). The part that runs on the VPS is vps-remote.sh.
set -euo pipefail
cd "$(dirname "$0")/.."

die() {
	echo "$*" >&2
	exit 1
}

action=${1:-}
host=${2:-}
[[ -n $host && $host != -* ]] || die "set VPS to the ssh host of the server, for example: make deploy-vps VPS=my-vps"

remote() {
	ssh "$host" bash -s -- "$@" <scripts/vps-remote.sh
}

# Sets arch to the architecture of the VPS, in Go's words.
find_arch() {
	local platform
	platform=$(ssh "$host" uname -sm)
	case $platform in
	"Linux x86_64") arch=amd64 ;;
	"Linux aarch64") arch=arm64 ;;
	*) die "$host is \"$platform\": only Linux on x86_64 and aarch64 is supported" ;;
	esac
}

# Builds main for the VPS and leaves the binary there as milepost.new. The cheap
# checks come first, so a wrong host name does not cost a build.
stage() {
	local branch arch
	branch=$(git branch --show-current)
	[[ $branch == main ]] || die "the VPS gets only main (on $branch)"
	find_arch
	remote "check-$1" "$VERSION"
	go test -count=1 -run TestMigrationsApplyToFreshDatabase ./internal/store/
	make build-linux LINUX_ARCH="$arch" VERSION="$VERSION"
	ssh "$host" mkdir -p .local/bin
	scp "bin/milepost-linux-$arch" "$host:.local/bin/milepost.new"
}

units() {
	ssh "$host" mkdir -p .config/systemd/user
	scp deploy/systemd/milepost.service deploy/systemd/milepost-backup.service deploy/systemd/milepost-backup.timer \
		deploy/systemd/milepost-updater.path deploy/systemd/milepost-updater.service \
		"$host:.config/systemd/user/"
}

# Copies the off-site backup to the VPS and starts it. The first copy of a large
# database takes minutes in which nothing is printed, hence the keep-alive.
offsite() {
	remote check-offsite
	ssh "$host" mkdir -p .config/systemd/user .local/bin
	scp scripts/offsite.py "$host:.local/bin/milepost-offsite"
	scp deploy/systemd/milepost-litestream.service deploy/systemd/milepost-offsite.service \
		deploy/systemd/milepost-offsite.timer "$host:.config/systemd/user/"
	ssh -o ServerAliveInterval=30 "$host" bash -s -- offsite <scripts/vps-remote.sh
}

# Measures this checkout on the VPS with made-up data, next to the installed
# server and without touching it. Any branch may be measured.
load_test() {
	local arch status=0 dir=milepost-loadtest-bin
	find_arch
	make build-linux LINUX_ARCH="$arch" VERSION="$VERSION"
	CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "bin/loaddata-linux-$arch" ./internal/cmd/loaddata
	ssh "$host" mkdir -p "$dir"
	scp "bin/milepost-linux-$arch" "$host:$dir/milepost"
	scp "bin/loaddata-linux-$arch" "$host:$dir/loaddata"
	scp scripts/load-test.py "$host:$dir/load-test.py"
	# LOAD_TEST_ARGS is split into words on purpose. The keep-alive is for the
	# minutes in which a step prints nothing.
	# shellcheck disable=SC2086
	ssh -o ServerAliveInterval=30 "$host" python3 "$dir/load-test.py" --bin "$dir" ${LOAD_TEST_ARGS:-} || status=$?
	ssh "$host" rm -r "$dir"
	return "$status"
}

: "${VERSION:=$(git describe --tags --match 'v*' --always --dirty)}"

case $action in
install)
	stage install
	units
	remote install "$VERSION"
	;;
units)
	units
	remote units
	;;
offsite)
	offsite
	;;
update | update-nobackup)
	stage update
	remote "$action" "$VERSION"
	echo "Runners keep working if their protocol is at most one behind the server. Update each one soon all the same: make install, then restart its agent."
	;;
load-test)
	load_test
	;;
rollback | rollback-db)
	remote "$action"
	;;
*)
	die "usage: vps.sh install|units|offsite|update|update-nobackup|load-test|rollback|rollback-db HOST"
	;;
esac
