# fuda: remote update from the Web UI

Status: superseded by the
[web update design](2027-01-01-milepost-web-update-design.md), and kept for the
reasons behind the decisions.

What was replaced is how a new version is made and delivered: the worktree, the
tests and the build on the Mac, `updater.repo_path` and `updater.path`. An update
now installs a signed binary that CI built. The rest was kept: a separate updater
process, `config check` and the smoke test before the swap, the backup, the swap
by rename, the health check, and the automatic rollback with the database. Where
the two documents differ, the newer one wins.

The decisions in section 2 were made by the owner in the design conversation on
the task. Section 2.9 was added after the first deploy of the updater broke the
production server.

## 1. Goal

Today the owner updates the production server by running `make deploy` on the
server's Mac. To develop fuda entirely from a remote device, the same update must be
startable from the Web UI. Distribution stays "build main from source". There
is no GitHub Release and no prebuilt artifact.

The part of the problem that "this installs arbitrary programs" is settled
outside this design: the network exposure (Tailscale) is the owner's decision
and is not weakened or defended here. This spec only keeps accidental and
agent-initiated updates away (section 2.3).

### Facts about the current setup

- `make deploy` runs, in order: the main-branch guard, the
  `TestMigrationsApplyToFreshDatabase` test, `fuda data backup` through the
  running server, `make install` (a Go build with the Web UI embedded), and
  `launchctl kickstart -k gui/<uid>/com.ksoichiro.fuda`.
  `make deploy-nobackup` is the same without the backup, for a server that is
  down.
- `GET /api/v1/health` returns `version`. The Web UI left rail already shows
  it, and reads it from health on purpose, because the Service Worker's
  precached `index.html` is not invalidated by a Go-only update
  (`2026-10-24-fuda-web-design.md`).
- Production, preview and backup run as launchd agents with the same
  `/bin/sh -c 'exec "$HOME/go/bin/..." >> "$HOME/Library/Logs/...log" 2>&1'`
  form and no `PATH`.
- `com.ksoichiro.fuda-backup` already runs a subcommand of the same binary
  (`fuda data backup`) as a separate agent.
- `fuda data backup` exists. There is no restore command.
- The actor is the `X-Milepost-Actor` header. Any client can set it to any value.
- Code in `main` has already passed `make ci` and `make web-e2e` locally (see
  AGENTS.md), so an update does not run the full CI.

## 2. Decisions

### 2.1 Failure recovery: automatic rollback including the database

The updater keeps the previous binary and the pre-update backup. After the
restart it polls `GET /api/v1/health`. If the new server does not answer with
the expected `version` in time (60 seconds, not counting the time the server
spends on migrations), or it dies during a migration, the updater rolls back by
itself:

1. stop the production agent,
2. restore the pre-update backup into the data directory,
3. put the previous binary back,
4. start the agent and check health again.

Migrations only go forward and the new binary applies them on start, so a
binary-only rollback can leave a database the old binary cannot open. That is
why the restore is part of the automatic path, not a manual step. This needs a
new restore command, `fuda data restore <backup>` (section 3.4).

If the second health check also fails, the updater stops, marks the update
`failed`, and leaves the backup and both binaries in place for a manual
recovery on that Mac. It never loops.

### 2.2 Who runs the update: a separate launchd agent, same binary

`launchctl kickstart -k` kills the server, so the server cannot finish the
procedure or judge the health check afterward. A separate process does the
work. The server only records a request and shows the status.

The updater is a subcommand of the fuda binary, `fuda updater run`, run by its
own launchd agent `com.ksoichiro.fuda-updater`. It is not a second binary like
`cmd/fuda-preview`.

- Distribution stays `make install` once. The extra setup is copying one plist
  and `launchctl bootstrap`, like the backup agent.
- The updater's code is updated and rolled back together with the server, so
  they never drift apart.

Because the updater replaces its own binary, the spec requires:

- The new binary is written to a temporary file in the same directory and put
  in place with `rename(2)`, never overwritten in place. The running updater
  keeps its old inode and finishes the procedure.
- After the health check passes, the updater asks launchd to restart its own
  agent (`kickstart -k` of `com.ksoichiro.fuda-updater`, as its last step) so
  the next update runs new updater code.
- On rollback the previous binary is renamed back, which also restores the
  previous updater code.

### 2.3 Who may start an update: humans in the Web UI

An agent that could start an update could put unreviewed code into production
through a prompt injection. The update API is therefore:

- **not** exposed as an MCP tool and not in the `fuda` CLI,
- a REST endpoint that rejects the request unless `X-Milepost-Actor` is a human
  actor: the server rejects `unknown`, the MCP default actor `agent`, the
  default actors of the agent CLIs (`claude-code`, `codex`), and any request
  carrying an `X-Milepost-Agent` header (agent sessions set it), with 403,
- confirmed in the Web UI with a dialog that shows the commit to be built
  (section 2.4) and the warnings of section 2.6.

Limit, stated on purpose: the header can be set by any client, so this is not a
strict human check. An agent on the same machine can already run `make deploy`
itself. What this protects is accidental starts and the agents' ordinary path
(MCP and CLI), nothing more. A stronger check (a confirmation code typed per
update) was considered and not chosen because it adds steps for no change in
what an attacker on the machine can do.

### 2.4 The build target is a pinned commit of `main`

The working tree at the project's `repo_path` may be dirty or in the middle of
a merge, so the updater never builds from it. When the owner opens the dialog,
the server resolves `main` to a SHA and shows it. The request carries that SHA.
The updater:

1. checks that the SHA is reachable from `main` (the main-only guard of
   `make deploy` is kept) and that it differs from the running build,
2. creates a temporary worktree at that SHA under its own work directory,
3. builds from there, and removes the worktree at the end, success or not.

"Check for updates" (a button next to "Update", `POST /api/v1/updater/check`,
human actor only) is how local `main` follows `origin/main` without a hand on
the server's Mac. It runs `git fetch origin` in `repo_path`, then moves local `main`
to `origin/main` only when that is a fast-forward: `git merge --ff-only` when
`main` is checked out (git refuses if local changes are in the way), and
`git branch -f main origin/main` otherwise. A `main` with local commits that
are not on origin, or one that diverged, is left alone and explained in the
response, because the owner may be updating to a commit merged locally. A fetch
failure (for example no SSH credentials under launchd) is a 502 with git's
message. The update itself never fetches: it builds the SHA the dialog showed.

If `main` moved between the dialog and the click, the request still builds the
SHA the owner saw. A newer `main` is a new update.

### 2.5 Quality gate: minimal checks, no full CI

Before touching production the updater runs, in the temporary worktree:

1. `TestMigrationsApplyToFreshDatabase`,
2. the build (`make install`'s steps, written to a staging path, not to
   `~/go/bin`),
3. a smoke test: start the staged binary with a throwaway data directory on a
   free port and wait for `GET /api/v1/health` to answer with the new version,
   then stop it. `internal/preview/start.go` and `internal/preview/process.go`
   already do the start-and-wait part for preview servers and are the model.

Any failure ends the update as `failed` before the backup or the restart, so
production is untouched.

### 2.6 Running work is warned about, not waited for

A restart interrupts the long jobs that run inside the server process. The
dialog lists them: Refine runs, relation scans, Refine analyses, finish and
merge jobs, and agent sessions that are still starting (their background start
dies with the server). Running and idle agent sessions are not listed: their
host processes are detached and survive a restart. The owner may continue anyway. There is no
"wait until idle" mode: one job that never ends would delay the update
without bound and make the restart time unpredictable. Interrupted work is picked up by the existing recovery (Refine
runs and jobs are marked failed on start).

The list comes from the server at dialog time, and again from the server when
the request is accepted, so the owner confirms against current data.

### 2.7 Build environment

The updater's plist sets `PATH` explicitly to the directories of `go`, `pnpm`
and `node` (they live under `mise` and `~/go/bin`, not in launchd's default
`PATH`). The setup is documented in `deploy/README.md` and the plist is checked
into `deploy/launchd/`. The full build output is written to a log file per
update and the Web UI shows it (section 3.3).

### 2.8 Version skew in open clients

After an update, open browsers keep an old UI. The left rail already reads
`version` from health. When the value changes between two polls, the UI shows
"Updated, reload" with a reload button. It never reloads by itself, so an
unsaved edit is not lost.

Pressing Reload reloads the page once, onto the new build. A plain reload
would still be answered by the old service worker with its precached
`index.html`, and the new worker taking control a few seconds later would
reload the page a second time. So the button first asks the browser to check
for a new worker. When one is installing, the button is disabled and reads
"Loading the new version…" until the new worker takes control, then the page
reloads. When there is no new worker (a deploy that changed only the Go side,
or no service worker at all, as on the dev server), or the check fails, it
reloads at once. If the new worker has not taken control after 15 seconds, it
reloads anyway.

Offline write queue (`2026-11-08-fuda-offline-write-queue-design.md`): queued
writes replay against the new server. The plan must include a check that a
queue written by the old UI replays against the new API, and the rule that an
API change which breaks stored queue entries needs a migration of the queue or
a version bump of its storage format. The existing `web/e2e/offline.spec.ts`
flow is the base for that test.

Checked while planning: the queue (IndexedDB `milepost-offline`, store `writes`) holds
plain descriptions of task updates, moves, creations and comments, with no
stored schema of the server. A refused entry becomes `failed` with the
server's message and waits for the owner, so a changed API cannot lose it
silently. This update adds endpoints only and changes no existing one, so no
queue migration is needed. A later API change that renames a field of those
four request bodies must handle stored entries in the same change.

### 2.9 Config file compatibility across binaries

What happened: `[updater] repo_path` was added to `~/.config/fuda/config.toml`
(file modified 20:52) while the running binary was from before the updater. It
rejected the unknown key, exited at start, and launchd's KeepAlive restarted it
in a loop. `make deploy-nobackup` replaced the binary and the server came back
at 20:58. The config file is shared by every binary, and nothing ordered the
config edit and the binary swap.

Decision: `config.Load` ignores keys it does not know and prints a warning to
stderr. A newer file then never stops an older binary from starting, whatever
the order of the edit and the swap, and an updater rollback to the previous
binary needs no config handling. `config.Load` still fails on a syntax error
or a bad value, because there is nothing safe to start from.

The typo detection this gives up moves to `fuda config check`, which exits
non-zero for a syntax error, a bad value or an unknown key. It runs from the
build that is about to be installed:

- `make deploy` runs it (`go run ./cmd/fuda config check`) before the backup.
  `make deploy-nobackup` does not, because it is the recovery path and a
  failing check would block it.
- The updater runs the staged binary's `config check` in the build step, after
  `make install` into the stage directory and before the smoke test. The smoke
  test points `XDG_CONFIG_HOME` at a throwaway directory, so this is the only
  step that reads the production file. A failure ends the update before the
  backup and the swap.

Rejected: moving the updater keys out of `config.toml` (fixes only this table,
not later keys), ordering the writes (cannot be enforced on a hand-edited file
and does not help rollback), and saving and restoring `config.toml` in the
rollback (covers only updater runs).

First install of the updater, with an old binary still running: run `make
deploy` first, then register the launchd agent, then add `[updater]`, then
restart. With the warning behaviour an early `[updater]` no longer stops the
old binary, but it does nothing until the new one runs. A Web UI hint for a
missing updater agent is not built.

## 3. Changes

### 3.1 State and request hand-off

The server and the updater share a small state directory, `updater/` under the
data directory, because the server must stay a pure request recorder and the
updater must work while the server is down.

- `request.json`: written atomically by the server on accept (`sha`, requested
  by, time). The updater consumes it and deletes it.
- `status.json`: written atomically by the updater. Fields: `state`
  (`idle`, `testing`, `building`, `backing_up`, `swapping`, `verifying`,
  `rolling_back`, `succeeded`, `failed`, `rolled_back`), `sha`, `from_version`,
  `to_version`, `started_at`, `finished_at`, `message`.
- `logs/<timestamp>.log`: the output of each update.

How the updater notices a request (watching the directory, or launchd
`WatchPaths` on `request.json`) is an implementation choice for the plan. Only
one update runs at a time. A second request while `state` is not final is
409 (`store.ErrConflict`).

### 3.2 API

- `GET /api/v1/updater`: `status.json`, the `main` SHA the server resolved,
  the running version, and the list of running work (section 2.6). Read-only,
  open to any actor.
- `POST /api/v1/updater/requests` with `{sha}`: the human-actor check of
  section 2.3, the 409 above, then write `request.json`. Returns 202.
- `GET /api/v1/updater/logs/{name}`: the log text, from the file, read-only.
  Names are validated against the `logs/` listing, never joined to a path.

All three appear in the generated OpenAPI. None is registered as an MCP tool.
During a restart the endpoints are unavailable, so the UI shows the status it
last had and polls until health answers (section 3.3).

### 3.3 Web UI

A "Server update" section in Settings (not in the task flow):

- running version, available `main` SHA with its subject line, and an
  "Update" button that opens the confirmation dialog of section 2.3,
- while an update runs: the `state`, a log tail, and polling that tolerates the
  server being down. The UI shows "reconnecting" instead of an error banner,
- on `failed` or `rolled_back`: the message and a link to the log,
- the "Updated, reload" notice of section 2.8.

### 3.4 CLI and Makefile

- `fuda updater run`: the updater loop for the launchd agent.
- `fuda data restore <backup>`: new. Refuses to run while a server holds the
  data directory, replaces the database with the backup (keeping the replaced
  files under a timestamped name), and reports what it did. It opens the
  database as the one exception to the single-owner rule, so it is a
  maintenance command like `server run`, not a client command. The AGENTS.md
  rule "only `fuda server run` opens the SQLite file" is updated in the same
  change.
- `fuda config check`: new, see section 2.9. A no-client command.
- `make deploy` and `make deploy-nobackup` stay as the manual path and as the
  recovery when the updater itself is broken. The staged build in section 2.5
  reuses the Makefile steps so the two paths cannot diverge.

### 3.5 Files

New: `internal/updater/` (state files, steps, rollback, smoke test),
`internal/cli/updater.go`, `deploy/launchd/com.ksoichiro.fuda-updater.plist`,
the Settings section in `web/`. Changed: `internal/server/` (endpoints and the
running-work list), `internal/cli/data.go` (restore), `deploy/README.md`,
`AGENTS.md` (layout and the SQLite rule).

## 4. Tests

- Updater steps against a fake runner: each failing step ends in the right
  state without touching production, and a failed health check triggers the
  rollback order of section 2.1, including a failed second check.
- A rollback test with a real database and a fake "new" binary that applies a
  migration and then fails health: after rollback the old schema is back.
- `fuda data restore`: refuses while a server holds the data directory,
  restores a backup made by `fuda data backup`, keeps the replaced files.
- Self-replacement: the rename keeps a running process's inode (a small
  process that stays running while its binary path is renamed over).
- API: 403 for `unknown`, the MCP default actor and a known agent actor, 409
  during a running update, 422 for a SHA that is not on `main`.
- Web: the dialog shows the SHA and the running-work warnings, the reconnect
  state, and the reload notice when `version` changes.
- The offline queue replay check of section 2.8.

## 5. Out of scope

- Prebuilt artifacts, GitHub Releases, update channels, scheduled or automatic
  updates. (The [web update design](2027-01-01-milepost-web-update-design.md) brings
  prebuilt binaries in a GitHub Release and automatic updates of runners.)
- Updating `cmd/fuda-preview`'s binary (it keeps `make deploy-preview`).
- A strict identity check for the update API (section 2.3).
- Waiting for running work to finish (section 2.6).
- Updating hosts other than the Mac the server runs on.
