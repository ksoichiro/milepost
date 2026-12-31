# Off-site backup, and moving the server between machines

Status: the storage, the encryption, the two ways to notify and the new machine
name were decided by the owner on 2026-12-30. Extends the VPS design
(`2026-12-29-milepost-linux-vps-design.md`), which left both topics open.

## 1. Intent

The nightly backup stays on the disk of the server and leaves out the images. When
the VPS is lost, everything is lost. This design keeps a copy of the database and
the images at another provider, and says how to get a server back from it.

It also covers moving the server from the Mac to the VPS and back, without losing
what was written after the move.

Goals: at most 24 hours of lost data, and a working server within 2 hours.

Not covered: backing up `config.toml`, the token and the credentials of the
storage. The owner keeps those in a password manager. The Mac as the server keeps
its local backups only.

## 2. How the owner uses it

Everything runs in a terminal. `deploy/README.md` has the commands.

**Set up**, once:

1. Create a bucket and a key at an S3-compatible provider, and a check at a
   monitoring service that raises an alarm when a ping stays away (the URL format of
   healthchecks.io).
2. On the VPS, install `litestream` and `rclone`, and write
   `~/.config/milepost/offsite.toml` with the bucket, the key and the ping URL.
3. On the Mac: `make install-vps-offsite VPS=my-vps`. It copies the script and the
   units, starts them, runs the first backup and prints its result.
4. On the VPS: `milepost push send "Test"`. The browsers that have notifications on
   show it.

**Every day** there is nothing to do. The database is copied all the time, and the
images once an hour. The same hourly run checks that the database copy is up to
date.

**When it fails**, a milepost notification "Off-site backup failed" arrives, once
per failure and not every hour. The monitoring service sends its own message, also
when the VPS or the server is down and nothing runs at all.
`journalctl --user -u milepost-offsite` on the VPS says what is wrong. After the
cause is fixed, the next run reports success by itself.

**Test a restore**, every few months or after a change of provider:
`milepost-offsite restore DIR` on any machine with the two tools, Python 3.11 or
later and a copy of `offsite.toml`. It fills an empty directory from the storage alone, checks the
database, and prints the number of rows and images and the time it took. It
does not touch a running server.

**Recover**: the same command with the data directory of a new machine, then a normal
start of the server, and `make install-vps-offsite` last.

**Move the server**, or move it back: stop the server, copy `milepost.db` and the
image directories, compare `milepost-offsite summary DIR` on both sides, start the
server on the other machine and change the address in the clients.

## 3. Decisions

- **Litestream for the database.** It copies each change shortly after it is
  written, so little is lost, and it uploads the changes and one snapshot a day
  instead of the whole database each time. Snapshots and changes are kept for 7
  days.
- **Litestream opens the database file.** The rule that only `milepost server run`
  opens it gets this second exception. Litestream does not change rows. It holds a
  read transaction and takes over the checkpoints. Restarts of the server, updates
  and `milepost data restore` work with it running, so nothing has to be stopped
  or reset for them.
- **The server waits for the write lock of Litestream.** Litestream takes it for a
  moment now and then. The server takes the lock when a write transaction starts, so
  that `busy_timeout` (5 seconds) applies. A transaction that reads first and asks for
  the lock later would fail at once with `SQLITE_BUSY`.
- **It looks for changes every 30 seconds instead of every second.** Each look that
  finds something is an upload, and providers charge per request. A server that
  writes all the time causes about 65 uploads a minute with the default and 4 with
  this setting. The loss grows from a second to half a minute.
- **rclone for the images, once an hour, without deleting.** Images never change after
  they are written. A copy that never deletes cannot carry a mistake over to the
  storage. Images deleted in milepost therefore stay in the bucket until the owner
  removes them there.
- **A restored database can be up to an hour newer than the images.** `restore` and
  `summary` count the images that the database mentions and that have no file.
- **Encryption is the provider's.** Litestream 0.5 has no encryption of its own.
- **One hourly run decides between success and failure.** It fails when the image copy
  fails, when Litestream is not running, when the latest writes do not reach the
  storage within 3 minutes, or when the newest snapshot is older than 26 hours. The
  state of the Litestream service alone would not do: it keeps running while the
  storage refuses its uploads. `litestream status` would not do either. After a start
  it names the transaction it found in the storage, and the rehearsal had a run that
  reported success before a new task was uploaded. So the run calls
  `litestream sync -wait` through the control socket, which reads the database and
  uploads, and then asks the storage for its newest transaction.
- **rclone gives up soon.** With its defaults a dead storage was reported after more
  than 6 minutes. With fewer retries it takes seconds, and the next run is an hour
  away at most.
- **An empty server does not replace a copy.** On a new machine the server starts with
  an empty database. Copied to the old prefix, that would be what `restore` gets. So
  `replicate` refuses to start when the server has no tasks, never replicated before,
  and the storage has a copy.
- **Two ways to notify.** The push goes through the server and names the reason. It
  cannot arrive when the server is down. The ping covers that and the case that the
  timer never ran. The ping carries no text, since it goes to another service.
- **A push is sent when the state changes to failed**, and tried again an hour later
  when the server did not take it. A push per run would be 24 a day.
- **`milepost push send` and `POST /api/v1/push/notifications`.** The notification
  comes from a script, and the VAPID key is in the database that only the server
  reads. Quiet hours apply as for any other notification. The answer has the number
  of registered browsers, so that a test shows when there are none. Runner tokens
  cannot use it.
- **One Python script with the standard library**, `scripts/offsite.py`, installed as
  `~/.local/bin/milepost-offsite`. `restore` has to work on a new machine before
  milepost is there. It writes the Litestream configuration itself, so that the
  settings are in one file. Credentials go to the tools through the environment only.
- **`offsite.toml` must not be readable by others.** The script refuses it otherwise.
- **Moving copies files.** `milepost data export` leaves out sessions, settings,
  runners and push subscriptions. The database file has all of it, with the push keys
  and the hashes of the runner tokens.
- **The VPS gets a machine name of its own**, and the clients are set to the new
  address. Taking over the name of the Mac was not tried.

## 4. Tests

- `internal/push`, `internal/server`, `internal/cli`: the notification through the
  API and the command, a missing title, a server without push.
- `scripts/tests/test_offsite.py`: `offsite.py` with stand-ins for `litestream`,
  `rclone`, `systemctl`, `milepost` and the monitoring service. Success, every way to
  fail, one push per failure, the refusals, restore and summary.
- `scripts/tests/test_vps.py`: `make install-vps-offsite` on the fake host.
- By hand on a Linux VM, with an S3 server and a database of the size of the real
  one: backup, storage down and up again, restore from the storage alone with the
  time, the move from the Mac and the move back.
