#!/usr/bin/env bash
# The part of vps.sh that runs on the VPS. It arrives on stdin, so all of it is in
# functions, and the last lines keep the commands from reading the script.
set -euo pipefail
# A dropped connection must not end an update between stop and start.
trap '' HUP PIPE

BIN=$HOME/.local/bin/milepost
STAGED=$BIN.new
PREV=$BIN.prev
STATE=${XDG_STATE_HOME:-$HOME/.local/state}/milepost
# A copy of its own, because the retention may delete the one in backups/ the
# same night.
PRE_UPDATE_DB=$STATE/pre-update.db
# The update from the web UI (internal/updater) uses the same lock, previous
# binary and database copy, so either one can undo the other's update.
LOCK=$STATE/update.lock
export XDG_RUNTIME_DIR=${XDG_RUNTIME_DIR:-/run/user/$(id -u)}

log() { echo "$*" || true; }

die() {
	echo "$*" >&2 || true
	exit 1
}

# Held until this script ends, however it ends.
lock() {
	mkdir -p "$STATE"
	chmod 700 "$STATE"
	exec 9>"$LOCK"
	flock -n 9 || die "another update of this server is running, maybe one from the web UI. Nothing was changed"
}

version_of() {
	local out
	out=$("$1" version)
	echo "${out#milepost }"
}

ctl() { systemctl --user "$@"; }

main_pid() { ctl show milepost.service --property=MainPID --value; }

# Waits 60 seconds for the version $1, not counting the time the server spends on
# migrations: with a large database that alone can take minutes. A server that
# dies ends the wait at once. systemd starts it again, so the process ID tells.
wait_health() {
	local version=$1 got pid now waited=0 migrating=0
	pid=$(main_pid)
	while ((waited < 60)); do
		got=$("$BIN" server status 2>&1 || true)
		[[ $'\n'$got == *$'\n'"ok $version "* ]] && return 0
		now=$(main_pid)
		if [[ $now == 0 || $now != "$pid" ]]; then
			log "the server stopped while it was starting"
			return 1
		fi
		if [[ $got == *"the database is being migrated"* ]]; then
			# Repeated, so that a quiet connection is not dropped on the way.
			((migrating % 30)) || log "the database is being migrated, waiting for it to finish"
			migrating=$((migrating + 1))
			waited=0
		else
			waited=$((waited + 1))
		fi
		sleep 1
	done
	return 1
}

# Asked before anything is written, or a forgotten VPS_RUN_AS would leave files in
# the home of the login user.
check_server() {
	[[ -x $BIN ]] || die "$BIN is missing: install the server first with make install-vps, or set VPS_RUN_AS when another user than $(id -un) runs it"
}

check_install() {
	[[ ! -e $BIN ]] || die "$BIN exists already: update it with make deploy-vps"
	# Without it the user's units stop at logout and do not start at boot.
	[[ $(loginctl show-user "$(id -un)" --property=Linger --value 2>/dev/null) == yes ]] ||
		die "lingering is off for $(id -un): turn it on with loginctl enable-linger, or set VPS_RUN_AS when another user is to run the server (deploy/README.md)"
}

check_update() {
	# Going on would replace the previous version with the running one.
	[[ $(version_of "$BIN") != "$1" ]] || die "$1 is installed already. To restart it: systemctl --user restart milepost"
}

check_staged() {
	local got
	got=$(version_of "$STAGED")
	[[ $got == "$1" ]] || die "the uploaded binary is $got, expected $1"
	"$STAGED" config check || die "config check failed, nothing was changed"
}

# The service is not started here: the path unit does that when there is a
# request, and the service runs once at boot.
enable_updater() {
	ctl enable milepost-updater.service milepost-updater.path
	ctl restart milepost-updater.path
}

install_server() {
	check_install
	check_staged "$1"
	mv "$STAGED" "$BIN"
	ctl daemon-reload
	ctl enable --now milepost.service milepost-backup.timer
	enable_updater
	wait_health "$1" || die "the server did not become healthy, see: journalctl --user -u milepost"
	log "milepost $1 is running"
}

update_server() {
	local version=$1 backup=$2 old path
	check_update "$version"
	check_staged "$version"
	old=$(version_of "$BIN")
	if [[ $backup == yes ]]; then
		path=$("$BIN" data backup | tail -n 1) ||
			die "the backup failed, nothing was changed. If the server is down: make deploy-vps-nobackup"
		cp "$path" "$PRE_UPDATE_DB"
		log "backup: $path"
	else
		# One from an earlier update must not look like it belongs to this one.
		rm -f "$PRE_UPDATE_DB"
	fi

	ctl stop milepost.service
	mv "$BIN" "$PREV"
	mv "$STAGED" "$BIN"
	if ctl start milepost.service && wait_health "$version"; then
		log "updated from $old to $version"
		return
	fi

	log "$version did not become healthy, going back to $old. Its last log lines:"
	journalctl --user -u milepost.service -n 20 --no-pager || true
	ctl stop milepost.service || true
	if [[ $backup == yes ]]; then
		"$PREV" data restore "$PRE_UPDATE_DB" >/dev/null ||
			log "could not restore $PRE_UPDATE_DB, the database stays as the new version left it"
	fi
	mv "$BIN" "$BIN.failed"
	mv "$PREV" "$BIN"
	ctl start milepost.service || true
	wait_health "$old" || die "the update failed and $old does not answer either, see: journalctl --user -u milepost"
	die "the update failed, $old is running again"
}

roll_back() {
	local with_db=$1 old
	[[ -x $PREV ]] || die "there is no previous version ($PREV)"
	[[ $with_db == no || -f $PRE_UPDATE_DB ]] || die "$PRE_UPDATE_DB is missing: the last update took no backup"
	old=$(version_of "$PREV")
	ctl stop milepost.service
	# First, while the current binary is still in place: when it fails, starting
	# the server again undoes the stop.
	if [[ $with_db == yes ]] && ! "$PREV" data restore "$PRE_UPDATE_DB" >/dev/null; then
		ctl start milepost.service || true
		die "could not restore $PRE_UPDATE_DB, the version was not changed"
	fi
	mv "$BIN" "$BIN.failed"
	mv "$PREV" "$BIN"
	ctl start milepost.service
	wait_health "$old" || die "$old does not answer, see: journalctl --user -u milepost"
	log "rolled back to $old"
}

check_offsite() {
	local tool config=${XDG_CONFIG_HOME:-$HOME/.config}/milepost/offsite.toml
	"$BIN" push send --help >/dev/null 2>&1 ||
		die "the installed milepost cannot send notifications yet: update it first with make deploy-vps"
	for tool in litestream rclone; do
		command -v "$tool" >/dev/null || die "$tool is not installed (deploy/README.md, \"Off-site backup\")"
	done
	[[ -f $config ]] || die "$config is missing (deploy/README.md, \"Off-site backup\")"
}

install_offsite() {
	chmod 755 "$HOME/.local/bin/milepost-offsite"
	ctl daemon-reload
	ctl enable milepost-litestream.service
	ctl restart milepost-litestream.service
	log "making the first off-site backup, which takes minutes with a large database"
	"$HOME/.local/bin/milepost-offsite" run --wait 60 ||
		die "the off-site backup failed. Fix it and run this again. See also: journalctl --user -u milepost-litestream"
	# Not before the first copy is there, or a run in between would report a failure.
	ctl enable --now milepost-offsite.timer
}

main() {
	case $1 in
	install | check-install) ;;
	*) check_server ;;
	esac
	case $1 in
	check-server) ;;
	check-install) check_install ;;
	check-update)
		lock
		check_update "$2"
		;;
	install)
		lock
		install_server "$2"
		;;
	check-offsite) check_offsite ;;
	offsite) install_offsite ;;
	units)
		ctl daemon-reload
		ctl restart milepost-backup.timer
		enable_updater
		log "units replaced. The server uses them from its next restart: systemctl --user restart milepost"
		;;
	update)
		lock
		update_server "$2" yes
		;;
	update-nobackup)
		lock
		update_server "$2" no
		;;
	rollback)
		lock
		roll_back no
		;;
	rollback-db)
		lock
		roll_back yes
		;;
	*) die "unknown action $1" ;;
	esac
}

main "$@" </dev/null
exit
