# The server on a Linux VPS

Status: the build place and the `make deploy` guard were decided by the owner on
2026-12-29. Extends section 3 of the main design (`2026-10-24-fuda-design.md`)
and the remote runner design (`2026-12-27-milepost-remote-runner-design.md`).

## 1. Intent

The server can run on a Mac under launchd. With remote runners it can also run on
a small Linux machine that is always on, while the Macs run the agents. That
needs a way to keep the server running on Linux, and to update it and go back
from the Mac with one command each.

Not covered here: creating the VPS, moving the production data to it, and backups
that leave the VPS.

## 2. How the owner uses it

Everything runs in a terminal on the Mac, in the main checkout of milepost. `VPS`
is the host name that `ssh` knows.

**First install**, once:

1. On the VPS, set the time zone, let the user's services run without a login,
   and write the token and the config file. `deploy/README.md`, "Server on a
   Linux VPS", has the commands.
2. On the Mac: `make install-vps VPS=my-vps`. It builds `main`, copies the binary
   and the systemd units, starts the server and the backup timer, and ends when
   the server answers.
3. Publish the server in the tailnet with `tailscale serve` on the VPS.

**Update**, whenever `main` has something new:

1. `make deploy-vps VPS=my-vps`. It checks and builds first, while the old server
   keeps running. Then it takes a backup, swaps the binary and restarts. Tasks
   cannot be used for a few seconds.
2. It ends with "updated from A to B". If the new version does not answer within
   60 seconds, or stops while it starts, the command puts the old version and the
   backup back, says so and fails. Nothing has to be cleaned up. Migrations of a
   large database can take minutes. The command waits for them, however long they
   take, and says so.
3. Update the runners to the same commit: `make install` and a restart of the
   runner agent on each of them. The command prints a reminder and does not do
   it. The [web update design](2027-01-01-milepost-web-update-design.md) replaces
   this step once it is built: runners follow the server by themselves, and one
   protocol generation of difference is allowed.

**Going back**, when the new version runs but is not good:

- `make rollback-vps VPS=my-vps` puts the previous binary back and keeps the
  database. Everything written since the update stays.
- `make rollback-vps-db VPS=my-vps` also puts back the database from before the
  update. Every write since then is lost. This is for an update whose migrations
  the previous version cannot work with.

Only the last update can be undone.

**`make deploy` by habit** after the server has moved: it stops at once, says that
the configured server is on another machine and names `make deploy-vps`. Nothing
on the Mac is changed.

## 3. Decisions

- **Build on the Mac.** A VPS with 1 GB of memory should not build the web UI, and
  needs no Go, Node or checkout this way. The SQLite driver is pure Go, so
  `GOOS=linux` is enough. The architecture comes from `uname -sm` on the VPS.
  This stays the way to recover. Updates from the web UI will use binaries built
  by CI ([web update design](2027-01-01-milepost-web-update-design.md)).
- **`make deploy` refuses a server that is elsewhere, and there is a command of its
  own for the VPS.** The backup in `make deploy` goes to the configured URL and the
  restart goes to launchd on the Mac, so without the check it would back up the
  VPS and restart an old server on the Mac. `make deploy-nobackup` has the same
  check. It reads only the URL, so an unknown key does not stop a recovery. Local
  means `localhost` or a loopback address. `MILEPOST_URL=http://127.0.0.1:3832`
  in front of the command deploys on the Mac in spite of the config file.
- **systemd user units.** The server needs no root. Lingering starts them at boot.
- **`KillMode=process`.** Agent sessions on the server's machine are separate
  processes that outlive a server restart. systemd's default stops every process
  of the unit.
- **`Restart=on-failure` without a start limit**, like `KeepAlive` under launchd.
- **The backup timer uses the host's time zone** and catches up after a boot. The
  host is set to the owner's zone, since the server also uses it for dates.
- **The order of the remote update of the Mac**: check the new binary against the
  real config, back up through the running server, stop, rename, start, compare
  the version in the health answer, and go back by itself on failure.
- **The time for migrations does not count towards the 60 seconds.** The server does
  not listen before they are done, so it writes its process ID to
  `milepost.db.migrating` next to the database while it applies them, and
  `milepost server status` reports that. A longer fixed limit would only move the
  problem and would leave a broken server down for longer. When the unit's main
  process changes or is gone, the update fails at once: systemd starts a server
  that died again, and it would migrate again without end.
- **The backup from before the update is kept as its own file**
  (`~/.local/state/milepost/pre-update.db`). The retention keeps one backup per
  day, so the one in `backups/` can be gone the next morning.
- **Skipping the backup and restoring the database are targets of their own**
  (`deploy-vps-nobackup`, `rollback-vps-db`), for the reason `deploy-nobackup` is
  one: neither should be a flag that is left on by mistake.
- **No `[updater]` on the VPS.** When this was written, "Server update" in the web
  UI built from a checkout and restarted with `launchctl`. The
  [web update design](2027-01-01-milepost-web-update-design.md) changed this, and
  the VPS can have an updater now.

## 4. Separate users on the VPS

Added on 2027-01-02. The owner decided: SSH only from the tailnet and on another
port, automatic security updates with a reboot at night, and that the owner
applies the settings by following `deploy/README.md`.

Whoever can run commands as the server's user must not be able to become root.
That user runs the agent sessions on the VPS, and a hole in the server would give
its rights away. So there are two users:

| User | SSH | `sudo` | Password |
| --- | --- | --- | --- |
| login user | yes, with a key only | yes, with the password | strong, for `sudo` and the provider's console |
| server user | no | no | locked |

This does not protect the server token from an agent on the VPS, which is still
the same user as the server.

**How the owner uses it.** Once, the owner follows "Secure the VPS" in
`deploy/README.md`, in a terminal on the VPS, step by step. Each step that could
lock them out is checked in a second terminal before the old way in is closed.
After that the `make` commands for the VPS need the name of the server user:
`make deploy-vps VPS=my-vps VPS_RUN_AS=milepost`, or once
`export VPS_RUN_AS=milepost` in the shell profile. They ask for no password. Without
`VPS_RUN_AS` they work as before, for a VPS with one user. When it is forgotten, the
command stops before the build and names it.

- **The login user may become the server user without a password, and nobody else.**
  The `make` commands have no terminal to ask for a password in. The rule names the
  server user only, so root still needs the password.
- **The existing server user stays and the login user is new.** The data, token and
  units do not move.
- **Files go through `ssh` into the switched user, not through `scp`.** `scp` can
  write only as the login user, and a place that both users can reach would be one
  more thing to protect. A VPS with one user is served the same way, so there
  is one path to test.
- **The firewall limits SSH to the tailnet, not `ListenAddress`.** `sshd` would fail
  at boot when it starts before Tailscale has its address. The way in when Tailscale
  is down is the console of the provider.
- **No script applies the settings.** They depend on the image of the provider, and
  a mistake locks the owner out. They are commands to read and check one by one.

## 5. Tests

- `internal/cli`: `config require-local` with local, remote and broken input.
- `scripts/tests/test_vps.py`: `vps.sh` against a fake host (a temporary home and
  stand-ins for `ssh`, `sudo`, `systemctl` and the binary), each with one user and
  with two. Install, update, failed
  update, both rollbacks, and the refusals that must change nothing. Also that
  `make deploy` and `make deploy-nobackup` stop before any other step.
- By hand on a Linux VM: install, reboot, timer, update, rollback. The same after
  "Secure the VPS".
