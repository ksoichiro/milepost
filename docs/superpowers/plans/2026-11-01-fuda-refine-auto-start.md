# Refine auto start Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Start refine on its own for backlog tasks of opted-in projects once their title and body have not been edited for a set time.

**Architecture:** A per-project flag and a server-wide wait feed one store query. A 30-second loop in `internal/refine` calls the existing `Manager.Start` for each candidate. The refinement row created by `Start` is the only state, so restarts are safe.

**Tech Stack:** Go 1.26, SQLite (goose), Huma v2, React 19 + TypeScript.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-refine-auto-start-design.md`

## Global Constraints

- Actor of automatic runs: `fuda-auto-refine`.
- Default wait `5m`, minimum `1m`. Precedence: stored setting, then `[refine] auto_start_delay` / `FUDA_REFINE_AUTO_START_DELAY`, then default.
- Loop interval 30 seconds.
- Flag `refine_auto_start` defaults to off. On without `repo_path` is `ErrInvalid` (422).
- Candidate: flag on, `repo_path` set, project not archived, status category `backlog`, no `refinements` row of any state, last title/body edit (or `created_at`) at or before now minus the wait.
- Business rules live in `internal/store`; handlers only map. Test first. Commits are Conventional Commits in English, one per task, and never mention fuda task IDs.
- Run `make ci` before the final claim; quote the result.

## Review Focus

- Comment-only, priority-only or status-only update must not restart the wait (Task 2 test).
- A task whose only refinement failed or was interrupted is not picked again (Task 2 test).
- A manual Start racing the loop yields `ErrConflict`, which is skipped quietly (Task 3 test).
- Clearing `repo_path` while the flag is on is rejected, and so is archived-project selection (Tasks 1, 2).
- Export then import keeps `refine_auto_start` (Task 1 test).

---

### Task 1: Project flag and migration

**Files:**
- Create: `internal/store/migrations/00014_refine_auto_start.sql`
- Modify: `internal/model/model.go`, `internal/model/input.go`, `internal/store/project.go`, `internal/store/data.go`
- Test: `internal/store/project_test.go`, `internal/store/data_test.go`, `internal/server/api_data_test.go` (follow the `refine_auto_apply` cases)

**Interfaces:**
- Produces: `model.Project.RefineAutoStart bool` (`json:"refine_auto_start"`), `CreateProjectInput.RefineAutoStart *bool`, `UpdateProjectInput.RefineAutoStart *bool` (nil keeps the value; create default false).

- [ ] **Step 1: Write failing tests** in `project_test.go`: `TestProjectRefineAutoStartDefaultsOff`; `TestProjectRefineAutoStartNeedsRepoPath` (create and update with the flag true and no repo_path return `ErrInvalid`); `TestClearRepoPathWithAutoStartRejected`. In `data_test.go`: `TestExportImportKeepsRefineAutoStart`.
- [ ] **Step 2: Run** `go test ./internal/store -run 'AutoStart' ` and see them fail.
- [ ] **Step 3: Add migration** `ALTER TABLE projects ADD COLUMN refine_auto_start INTEGER NOT NULL DEFAULT 0` with a Down that drops it.
- [ ] **Step 4: Implement** the field in the model structs, `projectCols`/scan, create and update in `project.go` (validation inside the transaction, after repo_path and flag are merged), and the export/import column list in `data.go`. Mirror how `refine_auto_apply` is threaded through each; check the UnmarshalJSON default in `model.go` still treats a missing key as false.
- [ ] **Step 5: Run** `go test ./internal/store ./internal/model ./internal/server` and see them pass.
- [ ] **Step 6: Commit** `feat(store): add refine_auto_start project flag`.

### Task 2: Candidate query

**Files:**
- Modify: `internal/store/refine.go`
- Test: `internal/store/refine_test.go`

**Interfaces:**
- Produces: `func (s *Store) RefineAutoStartCandidates(ctx context.Context, before time.Time) ([]model.DisplayID, error)`, oldest last edit first.

- [ ] **Step 1: Write failing table test** `TestRefineAutoStartCandidates` with one eligible task and one case per exclusion: flag off, no repo_path, archived project, status todo, a refinement row in each of running/failed/interrupted/succeeded/applied/dismissed, title edited after `before`, body edited after `before`. Positive cases: edited before `before`, and a task that got only a comment, a priority change and a status change from backlog to backlog-category status after `before` (still eligible, since the wait is not restarted).
- [ ] **Step 2: Run** `go test ./internal/store -run RefineAutoStartCandidates` and see it fail.
- [ ] **Step 3: Implement** with one SQL query: last edit is `MAX(tasks.created_at, MAX(activity.at WHERE field IN ('title','body')))`; compare to `before` using the store's time format (`formatTime`). Join status category, project flag, `repo_path <> ''`, `archived_at IS NULL`, `NOT EXISTS` on refinements.
- [ ] **Step 4: Run** the test and see it pass.
- [ ] **Step 5: Commit** `feat(store): query tasks due for automatic refine`.

### Task 3: Wait setting and config

**Files:**
- Modify: `internal/config/config.go`, `internal/store/settings.go`, `internal/model/refine.go`, `internal/refine/manager.go`
- Test: `internal/config/config_test.go`, `internal/store/settings_test.go`, `internal/refine/manager_test.go`

**Interfaces:**
- Produces: `config.Refine.AutoStartDelay Duration` (`toml:"auto_start_delay"`, default 5m); `Store.RefineAutoStartDelay(ctx) (time.Duration, error)` returning 0 when unset; `Store.SetRefineAutoStartDelay(ctx, actor string, d time.Duration) error` (0 deletes); `refine.Config.AutoStartDelay time.Duration`; `Manager.AutoStartDelay(ctx) (time.Duration, error)` = stored, else config, else 5m; `model.RefineStatus` gains `RefineAutoStartDelay *string` and `RefineAutoStartDelayDefault string` (Go duration strings); the settings update input gains `RefineAutoStartDelay *string` (empty clears; below 1m is `ErrInvalid`).

- [ ] **Step 1: Write failing tests**: config default 5m, `FUDA_REFINE_AUTO_START_DELAY=10m`, invalid and `<1m` rejected; store set/get/clear; manager precedence stored > config > default, and settings update rejecting `30s`.
- [ ] **Step 2: Run** the three packages' tests and see them fail.
- [ ] **Step 3: Implement** following the `check_model` path end to end: config field, env var, validation message naming both the key and the variable; `settings.go` key `refine_auto_start_delay`; status/update structs in `internal/model/refine.go`; `manager.go` status and update handling (no probe needed, validate only).
- [ ] **Step 4: Run** the tests and see them pass.
- [ ] **Step 5: Commit** `feat(refine): add auto start delay setting`.

### Task 4: AutoStarter loop

**Files:**
- Create: `internal/refine/autostart.go`
- Modify: `internal/cli/server.go`
- Test: `internal/refine/autostart_test.go`

**Interfaces:**
- Consumes: Tasks 2 and 3.
- Produces: `const AutoActor = "fuda-auto-refine"`; `type AutoStarter struct`; `func NewAutoStarter(st AutoStore, starter AutoStartRunner, delay func(context.Context) (time.Duration, error), now func() time.Time) *AutoStarter`; `func (a *AutoStarter) Tick(ctx context.Context)`; `func (a *AutoStarter) Run(ctx context.Context, every time.Duration)`. Interfaces: `AutoStore{ RefineAutoStartCandidates(ctx, before time.Time) ([]model.DisplayID, error) }`, `AutoStartRunner{ Start(ctx, actor string, id model.DisplayID) (*model.Refinement, error) }`, with compile-time checks against `*store.Store` and `*Manager`.

- [ ] **Step 1: Write failing tests** with fakes and a fixed clock: `TestTickStartsCandidatesWithActor` (asserts actor and that `before = now - delay`); `TestTickSkipsConflictAndNotFound` (later candidates still start); `TestTickStopsOnUnavailable` (no further Start calls); `TestTickLogsOtherErrorsAndContinues`; `TestRunStopsOnContextDone`.
- [ ] **Step 2: Run** `go test ./internal/refine -run 'Tick|Run'` and see them fail.
- [ ] **Step 3: Implement** like `internal/autostart/scheduler.go` `Run`: tick now, then every interval. Use `errors.Is` for `store.ErrConflict`, `store.ErrNotFound`, `ErrUnavailable`.
- [ ] **Step 4: Wire** in `server.go` after the refine manager: `go refine.NewAutoStarter(st, manager, manager.AutoStartDelay, time.Now).Run(sigCtx, 30*time.Second)`.
- [ ] **Step 5: Run** `go test -race ./internal/refine ./internal/cli` and see them pass.
- [ ] **Step 6: Commit** `feat(refine): start refine automatically after a quiet period`.

### Task 5: API, CLI, MCP surface and OpenAPI

**Files:**
- Modify: whichever of `internal/cli/project*.go`, `internal/mcp/*.go`, `internal/client/*.go` expose `refine_auto_apply`; `web/src/api/schema.d.ts` (regenerated)
- Test: the existing tests next to each touched file

- [ ] **Step 1:** `grep -rn "auto_apply\|AutoApply\|auto-apply" internal cmd plugins` and list every surface beyond Task 1. If a surface (CLI flag, MCP tool field) exposes auto apply, add `--refine-auto-start` / `refine_auto_start` the same way with a test; if none does, add nothing.
- [ ] **Step 2:** Update the plugin or MCP instructions only if they mention auto apply.
- [ ] **Step 3:** Run the repo's OpenAPI generation (see the `openapi-check` target in the Makefile) and commit the regenerated `schema.d.ts`.
- [ ] **Step 4: Run** `make test` and `make openapi-check`; expect pass.
- [ ] **Step 5: Commit** `feat(api): expose refine auto start`.

### Task 6: Web UI

**Files:**
- Modify: `web/src/features/settings/ProjectSection.tsx`, `web/src/features/preferences/ServerSection.tsx`, `web/src/test/handlers.ts`
- Test: `web/src/features/settings/SettingsScreen.test.tsx`, the existing ServerSection test

- [ ] **Step 1: Write failing tests**: toggle "Refine auto start" next to auto apply sends `refine_auto_start`; it is disabled with a hint "Set a repository path first" while the path is empty; the Server section shows the delay with its default and saves a changed value; a value under 1m shows the server's 422 message.
- [ ] **Step 2: Run** `pnpm --dir web test` for those files and see them fail.
- [ ] **Step 3: Implement** both controls following the auto-apply toggle and the check-model field patterns. Update MSW handlers with the new fields.
- [ ] **Step 4: Run** `pnpm --dir web test` and `make web-size`; expect pass and under budget.
- [ ] **Step 5:** Update the refine design's non-goal line (no `AGENTS.md` Status paragraph: Status no longer lists features) with a pointer to this spec. Run `make ci` and quote the result.
- [ ] **Step 6: Commit** `feat(web): refine auto start controls`.

### Task 7: Per-tick start limit (added after review)

**Files:** `internal/model/refineautostart.go`, `internal/config/config.go`, `internal/store/settings.go`, `internal/store/refine.go`, `internal/model/refine.go`, `internal/refine/manager.go`, `internal/refine/autostart.go`, `web/src/features/preferences/ServerSection.tsx`, fixtures and tests next to each.

**Interfaces:** `model.DefaultRefineAutoStartLimit = 1`, `model.MaxRefineAutoStartLimit = 20`; `config.Refine.AutoStartLimit int`; `Store.RefineAutoStartLimit(ctx) (int, error)` (0 when unset), `Store.SetRefineAutoStartLimit(ctx, actor, n int) error` (0 deletes, out of range is `ErrInvalid`); `Store.RefineAutoStartCandidates(ctx, before, limit int)`; `Manager.AutoStartLimit(ctx) (int, error)`; `Settings.RefineAutoStartLimit *int`, `RefineAutoStartLimitDefault int`; `UpdateSettingsInput.RefineAutoStartLimit *int` (0 clears); `NewAutoStarter(st, start, delay, limit, now)`.

- [ ] Tests first: store honours `limit` and keeps oldest-first order; config default/env/invalid; setting round trip and precedence; update rejects 0<n<1 and n>20 without writing; `Tick` passes the limit to the store; web field saves only `refine_auto_start_limit`.
- [ ] Implement, regenerate OpenAPI, run `make ci`, commit `feat(refine): cap automatic starts per tick`.
