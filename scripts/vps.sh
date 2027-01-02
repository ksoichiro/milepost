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

# The user that runs the server, when it is not the one who logs in.
run_as=${VPS_RUN_AS:-}
[[ -z $run_as || $run_as =~ ^[a-z_][a-z0-9_-]*$ ]] || die "VPS_RUN_AS is \"$run_as\", which is not a user name"

# Runs a command as the user of the server, in its home. The shell on the VPS reads
# the words once more, as ssh always does. The keep-alive is for the minutes in
# which a step prints nothing.
on_vps() {
	if [[ -n $run_as ]]; then
		# sudo stays in the home of the login user, which the other one cannot read.
		set -- sudo -n -H -u "$run_as" sh -c "'cd && exec \"\$0\" \"\$@\"'" "$@"
	fi
	ssh -o ServerAliveInterval=30 "$host" "$@"
}

remote() {
	on_vps bash -s -- "$@" <scripts/vps-remote.sh
}

# Copies the file $1 to $2 in the home of the user of the server, with the mode $3.
# scp could write only as the user who logs in.
put() {
	on_vps sh -c "'cat >\"\$0\" && chmod \"\$1\" \"\$0\"'" "$2" "$3" <"$1"
}

put_units() {
	local unit
	on_vps mkdir -p .config/systemd/user
	for unit in "$@"; do
		put "$unit" ".config/systemd/user/${unit##*/}" 644
	done
}

# Sets arch to the architecture of the VPS, in Go's words.
find_arch() {
	local platform
	platform=$(on_vps uname -sm)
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
	on_vps mkdir -p .local/bin
	put "bin/milepost-linux-$arch" .local/bin/milepost.new 755
}

units() {
	put_units deploy/systemd/milepost.service deploy/systemd/milepost-backup.service \
		deploy/systemd/milepost-backup.timer deploy/systemd/milepost-updater.path \
		deploy/systemd/milepost-updater.service
}

# Copies the off-site backup to the VPS and starts it. The first copy of a large
# database takes minutes.
offsite() {
	remote check-offsite
	on_vps mkdir -p .local/bin
	put scripts/offsite.py .local/bin/milepost-offsite 755
	put_units deploy/systemd/milepost-litestream.service deploy/systemd/milepost-offsite.service \
		deploy/systemd/milepost-offsite.timer
	remote offsite
}

# Measures this checkout on the VPS with made-up data, next to the installed
# server and without touching it. Any branch may be measured.
load_test() {
	local arch status=0 dir=milepost-loadtest-bin
	find_arch
	make build-linux LINUX_ARCH="$arch" VERSION="$VERSION"
	CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -o "bin/loaddata-linux-$arch" ./internal/cmd/loaddata
	on_vps mkdir -p "$dir"
	put "bin/milepost-linux-$arch" "$dir/milepost" 755
	put "bin/loaddata-linux-$arch" "$dir/loaddata" 755
	put scripts/load-test.py "$dir/load-test.py" 644
	# LOAD_TEST_ARGS is split into words on purpose.
	# shellcheck disable=SC2086
	on_vps python3 "$dir/load-test.py" --bin "$dir" ${LOAD_TEST_ARGS:-} || status=$?
	on_vps rm -r "$dir"
	return "$status"
}

: "${VERSION:=$(git describe --tags --match 'v*' --always --dirty)}"

if [[ -n $run_as ]]; then
	on_vps true || die "cannot switch to $run_as on $host: see \"Secure the VPS\" in deploy/README.md"
fi

case $action in
install)
	stage install
	units
	remote install "$VERSION"
	;;
units)
	remote check-server
	units
	remote units
	;;
offsite)
	offsite
	;;
update | update-nobackup)
	stage update
	remote "$action" "$VERSION"
	echo "Runners follow this version by themselves. Preferences, Runners shows their progress and any that do not."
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
