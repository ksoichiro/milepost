#!/usr/bin/env bash
# Installs, updates and rolls back the milepost server on a Linux VPS over ssh.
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

# Builds main for the VPS and leaves the binary there as milepost.new. The cheap
# checks come first, so a wrong host name does not cost a build.
stage() {
	local branch platform arch
	branch=$(git branch --show-current)
	[[ $branch == main ]] || die "the VPS gets only main (on $branch)"
	platform=$(ssh "$host" uname -sm)
	case $platform in
	"Linux x86_64") arch=amd64 ;;
	"Linux aarch64") arch=arm64 ;;
	*) die "$host is \"$platform\": only Linux on x86_64 and aarch64 is supported" ;;
	esac
	remote "check-$1" "$VERSION"
	go test -count=1 -run TestMigrationsApplyToFreshDatabase ./internal/store/
	make build-linux LINUX_ARCH="$arch" VERSION="$VERSION"
	ssh "$host" mkdir -p .local/bin
	scp "bin/milepost-linux-$arch" "$host:.local/bin/milepost.new"
}

units() {
	ssh "$host" mkdir -p .config/systemd/user
	scp deploy/systemd/milepost.service deploy/systemd/milepost-backup.service deploy/systemd/milepost-backup.timer \
		"$host:.config/systemd/user/"
}

: "${VERSION:=$(git describe --tags --always --dirty)}"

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
update | update-nobackup)
	stage update
	remote "$action" "$VERSION"
	echo "Runners must run the same commit as the server. On each one: make install, then restart its agent."
	;;
rollback | rollback-db)
	remote "$action"
	;;
*)
	die "usage: vps.sh install|units|update|update-nobackup|rollback|rollback-db HOST"
	;;
esac
