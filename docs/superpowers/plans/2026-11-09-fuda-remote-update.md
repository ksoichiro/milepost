# Remote update Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Start the production update (today's `make deploy`) from the Web UI, with automatic rollback including the database.

**Architecture:** A new `internal/updater` package runs the update steps in a separate launchd agent (`fuda updater run`, same binary). The server only writes `request.json` and reads `status.json` in `<DataDir>/updater/`. A new `fuda data restore` command makes the database rollback possible. The Web UI gets a section in Preferences and an "Updated, reload" notice.

**Tech Stack:** Go (cobra, Huma v2, goose-migrated SQLite), React 19 + TypeScript, launchd.

**Spec:** `docs/superpowers/specs/2026-11-09-fuda-remote-update-design.md`

## Global Constraints

- Only `fuda server run` and `fuda data restore` open the SQLite file. The updater never opens it: it talks HTTP (`fuda data backup` through the running server) and calls `fuda data restore` as a subprocess. (Spec 3.4; AGENTS.md is updated in Task 1.)
- The update API is not an MCP tool and not a CLI command. (Spec 2.3)
- Human-actor check: 403 for `unknown`, `agent`, `claude-code`, `codex`, and the actor of any live agent session. (Spec 2.3)
- Build target is a SHA reachable from `main`, built in a temporary worktree. Never the `repo_path` working tree. (Spec 2.4)
- Gate before production is touched: `TestMigrationsApplyToFreshDatabase`, staged build, smoke test on a throwaway data dir and free port. (Spec 2.5)
- New binary is installed with `rename(2)`, never overwritten. The updater restarts its own agent as the last step. (Spec 2.2)
- Rollback order: stop agent, `fuda data restore`, previous binary back, start agent, health check. A failed second check ends as `failed` and never loops. (Spec 2.1)
- Running work is warned about, not waited for. (Spec 2.6)
- No fuda task IDs in code, docs, commits or PR text. Commits: English, Conventional Commits, `Co-Authored-By` trailer. Files end with a newline.

## Review Focus

- `request.json` written while a previous update is in a non-final state: 409, and the file is not overwritten.
- Server restarts (or is down) while the UI polls: the UI shows "reconnecting", not an error banner.
- `status.json` half-written or missing when read: treated as `idle`, never a 500.
- A log name such as `../../etc/passwd` or an absolute path: 404, never read.
- The SHA is not on `main`, or equals the running build: refused before any step runs.
- The updater is killed in the middle of a step (launchd restart): on the next start a non-final `status.json` is marked `failed` with a message, and a leftover `.prev` binary is reported, not silently reused.

## File Structure

- `internal/updater/state.go`: `State`, `Status`, `Request`, state-dir read/write helpers.
- `internal/updater/run.go`: `Config`, `Runner`, `Updater.Run` (the steps and the rollback).
- `internal/updater/loop.go`: `Loop` (poll `request.json`, mark stale statuses).
- `internal/updater/sha.go`: `MainSHA`, `OnMain`.
- `internal/cli/updater.go`: `fuda updater run`.
- `internal/cli/data.go`, `internal/datarestore/restore.go`: `fuda data restore`.
- `internal/server/api_updater.go`: three endpoints, human-actor check.
- `internal/store/running_work.go`: `Store.RunningWork`.
- `deploy/launchd/com.ksoichiro.fuda-updater.plist`, `deploy/README.md`.
- `web/src/features/preferences/UpdaterSection.tsx`, `web/src/features/shell/UpdatedNotice.tsx`.

---

### Task 1: `fuda data restore`

**Files:**
- Create: `internal/datarestore/restore.go`, `internal/datarestore/restore_test.go`
- Modify: `internal/cli/data.go` (add `newDataRestoreCmd`, register in `newDataCmd`), `AGENTS.md` (Rules and Layout: restore is the one other command that touches the SQLite file)

**Interfaces:**
- Produces: `datarestore.Restore(dataDir, backupPath string, now time.Time) (replaced []string, err error)`. The CLI is `fuda data restore <backup>` with annotation `noClientAnnotation` (it needs no server). It reads the data dir from `config.Load()` and `--data-dir`, like `server run`.

- [x] **Step 1: Write the failing tests** in `restore_test.go`: `TestRestoreReplacesDatabase` (a backup made by `store.Backup` of a DB with one task replaces a DB with none, and `store.Open` on the result lists that task), `TestRestoreKeepsReplacedFiles` (the old `fuda.db`, `fuda.db-wal`, `fuda.db-shm` are renamed to `<name>.replaced-<YYYYMMDD-HHMMSS>` and returned), `TestRestoreRefusesRunningServer` (a listener answering `GET /api/v1/health` at the configured URL makes it return `ErrServerRunning`, files untouched), `TestRestoreRejectsNonSQLite` (a text file as backup is an error, files untouched).
- [x] **Step 2: Run** `go test ./internal/datarestore/` and see it fail to compile.
- [x] **Step 3: Implement** `Restore` plus `var ErrServerRunning`. Check the server by `GET <url>/api/v1/health` (url argument added to the signature: `Restore(dataDir, backupPath, serverURL string, now time.Time)`; update the tests). Validate the backup by opening it read-only with `modernc.org/sqlite` and `PRAGMA integrity_check`. Copy the backup to a temp file in `dataDir`, then rename over `fuda.db`.
- [x] **Step 4: Wire the command** in `data.go`; `--json` prints `{"restored": path, "replaced": [...]}`. Add a CLI test in `cli_test.go` style for the success output.
- [x] **Step 5: AGENTS.md**: change the "Only `fuda server run` opens the SQLite file" rule to also name `fuda data restore` (offline maintenance), add `internal/updater/` and `internal/datarestore/` to Layout.
- [x] **Step 6: Run** `go test ./internal/datarestore/ ./internal/cli/` and expect PASS, then commit `feat(cli): add fuda data restore`.

### Task 2: Updater state files and SHA helpers

**Files:**
- Create: `internal/updater/state.go`, `internal/updater/sha.go`, with `state_test.go`, `sha_test.go`

**Interfaces:**
- Produces:
  - `type State string` with constants `StateIdle, StateTesting, StateBuilding, StateBackingUp, StateSwapping, StateVerifying, StateRollingBack, StateSucceeded, StateFailed, StateRolledBack` (string values `idle`, `testing`, `building`, `backing_up`, `swapping`, `verifying`, `rolling_back`, `succeeded`, `failed`, `rolled_back`) and `func (s State) Final() bool` (true for idle, succeeded, failed, rolled_back).
  - `type Status struct { State State; SHA, FromVersion, ToVersion, Message string; StartedAt, FinishedAt *time.Time }` (JSON tags snake_case as in the spec).
  - `type Request struct { SHA, RequestedBy string; RequestedAt time.Time }`.
  - `func ReadStatus(dir string) Status` (missing or invalid file is `Status{State: StateIdle}`), `WriteStatus(dir string, Status) error`, `WriteRequest(dir string, Request) error` (atomic; returns `ErrBusy` if the current status is not final or a request file exists), `ReadRequest(dir string) (Request, bool)`, `RemoveRequest(dir string) error`, `LogDir(dir string) string`, `ListLogs(dir string) []string`, `ReadLog(dir, name string) (string, error)` (name must equal one entry of `ListLogs`, else `ErrNotFound`).
  - `func MainSHA(ctx context.Context, repo string) (sha, subject string, err error)` and `func OnMain(ctx context.Context, repo, sha string) (bool, error)` (`git merge-base --is-ancestor`), both shelling out to `git -C repo`.

- [x] **Step 1: Write failing tests**: atomic write round trip; `ReadStatus` on a missing file and on `{` returns idle; `WriteRequest` returns `ErrBusy` while status is `building` and while a request file exists; `ReadLog("../x")`, `ReadLog("/etc/passwd")` and an unlisted name return `ErrNotFound`; `MainSHA`/`OnMain` against a `git init` temp repo with a side branch commit (on main true, side branch false, unknown SHA false).
- [x] **Step 2: Run** `go test ./internal/updater/`, see it fail.
- [x] **Step 3: Implement.** Atomic write is temp file in the same dir plus `os.Rename`. State dir layout is `<dir>/request.json`, `<dir>/status.json`, `<dir>/logs/<name>.log`.
- [x] **Step 4: Run** the tests, PASS, commit `feat(updater): add state files and SHA helpers`.

### Task 3: Update steps and rollback

**Files:**
- Create: `internal/updater/run.go`, `internal/updater/run_test.go`
- Modify: `Makefile` (`install` writes to `$(INSTALL_DIR)`, default `$(shell go env GOPATH)/bin`, so the updater can stage with `make install INSTALL_DIR=<stage>`)

**Interfaces:**
- Consumes: Task 2 types and helpers.
- Produces:
  - `type Runner interface { Run(ctx context.Context, dir string, log io.Writer, env []string, name string, args ...string) error }` and `ExecRunner{}`.
  - `type Config struct { StateDir, RepoPath, BinaryPath, Plist, Label string; Health func(ctx context.Context) (version string, err error); SmokeStart func(ctx context.Context, binary string) (version string, err error); Runner Runner; Now func() time.Time; HealthTimeout time.Duration; PATH string }`.
  - `func (u *Updater) Run(ctx context.Context, req Request) error` where `Updater` wraps `Config`. It updates `status.json` at every step and writes the log.

Steps of `Run`, in this order (each failing step before `backing_up` ends in `failed` with nothing in production changed):
1. `Status{testing}`: check `OnMain(req.SHA)` and `req.SHA`'s short describe differs from the running version; create worktree `git -C RepoPath worktree add --detach <work>/<ts> <sha>` (removed in a deferred call); run `go test -count=1 -run TestMigrationsApplyToFreshDatabase ./internal/store/` there.
2. `building`: `make install INSTALL_DIR=<stage>` there with `VERSION` from `git describe --tags --always` in the worktree. Then `SmokeStart(stage/fuda)` must return the same version.
3. `backing_up`: run `<BinaryPath> data backup`, keep the printed path.
4. `swapping`: `launchctl bootout gui/<uid>/<Label>`; rename `BinaryPath` to `BinaryPath+".prev"`; rename `stage/fuda` to `BinaryPath`; `launchctl bootstrap gui/<uid> <Plist>`.
5. `verifying`: poll `Health` until it returns the new version or `HealthTimeout`.
6. On success: `succeeded`, then `launchctl kickstart -k gui/<uid>/com.ksoichiro.fuda-updater` as the last call.
7. On a failure in steps 4 or 5: `rolling_back` per Global Constraints, ending `rolled_back` or `failed`. The restore runs the staged new binary (`<stage>/fuda data restore <backup>`), not `.prev`, because the previous release may not have the command yet (true for the first update). The staged binary stays until the update ends.

- [x] **Step 1: Write failing tests** with a fake `Runner` that records calls and a fake `Health`: `TestRunFailsBeforeBackupLeavesProductionUntouched` (migration test fails: no `launchctl`, no rename, status `failed`), `TestRunSmokeVersionMismatch`, `TestRunSuccessOrder` (assert the exact call order and that the last call is the updater's own `kickstart`), `TestRunRollbackOnHealthFailure` (calls after the failure: `bootout`, `<stage>/fuda data restore <backup>`, rename `.prev` back, `bootstrap`; status `rolled_back`), `TestRunSecondHealthFailureIsFailed` (no further steps, status `failed`, `.prev` and the backup left in place), `TestRunRejectsShaNotOnMain`. Also `TestSwapKeepsRunningInode` using real files: open a temp executable, rename another over its path, assert the first file descriptor still reads the old content.
- [x] **Step 2: Run** `go test ./internal/updater/`, see it fail.
- [x] **Step 3: Implement** `Run` as above; every command gets `PATH` from `Config.PATH` in its env and its output goes to the log file `logs/<RFC3339-ts>.log`. `Run` returns nil when the final state is `succeeded` and an error otherwise.
- [x] **Step 4: Makefile**: introduce `INSTALL_DIR ?= $(shell go env GOPATH)/bin` and use it in `install`. Run `make install INSTALL_DIR=$TMPDIR/stage` and check the binary exists there.
- [x] **Step 5: Run** `go test -race ./internal/updater/`, PASS, commit `feat(updater): add update steps with rollback`.

### Task 4: `fuda updater run`, smoke test and launchd agent

**Files:**
- Create: `internal/updater/loop.go`, `internal/updater/loop_test.go`, `internal/updater/smoke.go`, `internal/cli/updater.go`, `deploy/launchd/com.ksoichiro.fuda-updater.plist`
- Modify: `internal/cli/root.go` (register command), `internal/config/config.go` (new `Updater` section), `deploy/README.md`

**Interfaces:**
- Consumes: `Updater`, `Config` (Task 3).
- Produces:
  - `config.Updater{RepoPath string \`toml:"repo_path"\`; Plist string \`toml:"plist"\`; Path string \`toml:"path"\`}` with env `FUDA_UPDATER_REPO_PATH`, `FUDA_UPDATER_PLIST`, `FUDA_UPDATER_PATH`, and `Config.UpdaterDir() string` (= `<DataDir>/updater`). Empty `RepoPath` means the updater is not configured.
  - `updater.Loop(ctx context.Context, u *Updater, interval time.Duration)`: every `interval` calls `ReadRequest`, runs it, removes the file. On start, a non-final `status.json` becomes `failed` with message `interrupted by an updater restart`.
  - `updater.Smoke(ctx, binary string) (version string, err error)`: starts `<binary> server run` with `FUDA_DATA_DIR` a temp dir, `FUDA_LISTEN=127.0.0.1:<free port>`, waits for health (reuse the `waitHealthy` idea from `internal/preview/start.go`, copy the small function rather than exporting it), reads `version`, stops the process.

- [x] **Step 1: Write failing tests**: `TestLoopMarksStaleStatusFailed`, `TestLoopRunsRequestOnce` (fake updater; request file is consumed, second tick does nothing), `TestSmokeReturnsVersion` using the `os.Args[0]` helper-process pattern already used in `internal/agent` tests, `TestConfigUpdaterEnv`.
- [x] **Step 2: Run** them, see them fail.
- [x] **Step 3: Implement** loop, smoke, config and the cobra command (`Annotations: noClientAnnotation`, flags none, everything from `config.Load()`; `Health` is `client.Health` against `cfg.URL`).
- [x] **Step 4: plist and README.** The plist uses the same `/bin/sh -c 'exec "$HOME/go/bin/fuda" updater run >> "$HOME/Library/Logs/fuda-updater.log" 2>&1'` form, `KeepAlive`, and an `EnvironmentVariables` `PATH` with `/opt/homebrew/bin`, `$HOME/.local/share/mise/shims`, `$HOME/go/bin`, `/usr/bin:/bin` (launchd does not expand `$HOME` in plist values, so write the PATH inside the `sh -c` string with `export PATH=...`). `deploy/README.md`: a section "Remote update" with the `cp` and `launchctl bootstrap` steps, the three config keys, and the manual fallback `make deploy`. Run `plutil -lint` on the plist.
- [x] **Step 5: Run** `go test -race ./internal/updater/ ./internal/config/ ./internal/cli/`, PASS, commit `feat(updater): add fuda updater run and launchd agent`.

### Task 5: Server API

**Files:**
- Create: `internal/server/api_updater.go`, `internal/server/api_updater_test.go`, `internal/store/running_work.go`, `internal/store/running_work_test.go`
- Modify: `internal/server/server.go` (`Options.UpdaterDir`, `Options.UpdaterRepo`, register), `internal/cli/server.go` (fill the options from config), `internal/model` (new `RunningWork`), `web/openapi.json` and `web/src/api/schema.d.ts` (via `make openapi`)

**Interfaces:**
- Consumes: Task 2 helpers.
- Produces:
  - `model.RunningWork{Kind string; TaskID string; Detail string}` with kinds `agent_session`, `refine`, `relation_scan`, `refine_analysis`; `func (s *Store) RunningWork(ctx context.Context) ([]model.RunningWork, error)` built from `LiveAgentSessions`, `ListRunningRefinements`, and `relation_scans`/`refine_analyses` rows with `state = 'running'`.
  - `GET /api/v1/updater` returns `{configured bool, status Status, version string, main {sha, subject}, running_work []RunningWork, logs []string}`; with no `UpdaterRepo` it returns `configured: false` and nothing else.
  - `POST /api/v1/updater/requests` body `{sha}`: 503 when not configured, 403 when the actor is not human (`isHumanActor(actor string, live []model.AgentSession) bool`), 422 when `OnMain` is false, 409 on `ErrBusy`, else 202.
  - `GET /api/v1/updater/logs/{name}` returns `{name, text}` via `ReadLog`; `ErrNotFound` is 404.

- [ ] **Step 1: Write failing tests**: store `TestRunningWork` (one of each kind seeded, a finished one ignored); server `TestUpdaterRequestRejectsAgentActors` (table: no header, `agent`, `claude-code`, `codex`, the actor of a live session; each 403 and no file written), `TestUpdaterRequestHumanActor202`, `TestUpdaterRequestBusy409`, `TestUpdaterRequestShaNotOnMain422`, `TestUpdaterNotConfigured` (GET `configured:false`, POST 503), `TestUpdaterLogTraversal404`. Also in `internal/mcp` tests nothing new, but add `TestNoUpdaterTool` asserting no registered tool name contains `updater`.
- [ ] **Step 2: Run** them, see them fail.
- [ ] **Step 3: Implement** store query, handlers and wiring (`UpdaterDir: cfg.UpdaterDir()`, `UpdaterRepo: cfg.Updater.RepoPath`).
- [ ] **Step 4: Run** `make openapi`, then `go test -race ./internal/server/ ./internal/store/ ./internal/mcp/`, PASS, commit `feat(server): add the update API`.

### Task 6: Web UI

**Files:**
- Create: `web/src/features/preferences/UpdaterSection.tsx`, `UpdaterSection.test.tsx`, `web/src/features/shell/UpdatedNotice.tsx`, `UpdatedNotice.test.tsx`
- Modify: `web/src/api/queries.ts` (`useUpdater`), `web/src/api/mutations.ts` (`useRequestUpdate`), `web/src/features/preferences/PreferencesScreen.tsx` (render the section), `web/src/features/shell/AppLayout.tsx` (render the notice next to the version)

**Interfaces:**
- Consumes: the Task 5 endpoints through the generated `schema.d.ts`.
- Produces: `useUpdater()` polling every 2 s while `status.state` is not final and every 30 s otherwise, keeping the last data on a network error and exposing `reconnecting: boolean`.

- [ ] **Step 1: Write failing tests** (Vitest + Testing Library, in the style of `ServerSection.test.tsx`): `UpdaterSection` hidden when `configured` is false; shows version, main SHA and subject; the Update button opens a dialog that lists the running work and the SHA, and the confirm button sends `{sha}` with the actor header; while `building` it shows the state and a log tail; a failed fetch during an update shows "Reconnecting…" and no `role="alert"`; `failed` and `rolled_back` show the message. `UpdatedNotice` shows "Updated, reload" with a reload button only after `version` changes between two health reads, and never calls `location.reload` by itself.
- [ ] **Step 2: Run** `pnpm --dir web test -- UpdaterSection UpdatedNotice`, see them fail.
- [ ] **Step 3: Implement** the hooks, section, dialog (reuse the confirm dialog pattern from the Merge dialog under `web/src/features/agent`) and notice.
- [ ] **Step 4: Offline queue check.** Add to `web/e2e/offline.spec.ts` (or a unit test beside the queue code) a case that a queue entry written in the current storage format replays after the server version string changes. If the queue stores a format version, assert it; if not, record in the section "Offline write queue" of the spec that the queue stores plain request descriptions and needs no migration.
- [ ] **Step 5: Run** `pnpm --dir web test`, `pnpm --dir web lint`, PASS, commit `feat(web): add the server update section`.

### Task 7: Whole-branch checks

- [ ] **Step 1:** `make ci`, expect green (quote the result; known flakes in `internal/agent` are rerun individually and reported).
- [ ] **Step 2:** `make web-e2e`, expect green (quote the result).
- [ ] **Step 3:** One end-to-end dry run against a throwaway server: `FUDA_DATA_DIR=$(mktemp -d) ./bin/fuda server run` with `FUDA_UPDATER_REPO_PATH` set to this repository, open the Preferences section with `make preview`, confirm the section renders and the Update button posts a request. The real launchd swap is not exercised here (needs `make deploy` and a bootstrapped agent by the owner); say so in the report.
- [ ] **Step 4:** push the branch, open the PR, link it to the task, record commit SHAs as a task comment.
