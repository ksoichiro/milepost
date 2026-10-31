# fuda agent auto start Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** A scheduler in the fuda server that, inside owner-set weekly time windows, starts agent sessions on `todo` tasks of chosen projects, keeping at most N agents working.

**Architecture:** A new package `internal/autostart` holds the window math and the scheduler loop. It reads one JSON server setting through the store, picks candidates with a store query, and starts sessions through the existing `agent.Manager.Start` with a new `Trigger`. The settings endpoints carry the new object and a read-only status. The web Preferences "Server" section gets an "Agent auto start" form.

**Tech Stack:** Go 1.26, SQLite (goose migrations), Huma v2, React 19 + TypeScript, Vitest.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-agent-auto-start-design.md`

## Global Constraints

- Never write fuda task IDs into files, commits, branches or PRs.
- Every write by the scheduler uses the actor `fuda-auto-start`.
- Times are the server's local zone (`time.Local`); window start inclusive, end exclusive; end <= start means past midnight, owned by the start weekday.
- Weekday keys: `mon tue wed thu fri sat sun`. Times `HH:MM` (00:00 to 23:59).
- `max_working` 1 to 10, default 1. Default prompt `{id} をやって`. Default `permission_mode` `auto`. Model choices `"" fable opus sonnet haiku`; effort `"" low medium high xhigh max`; mode `"" auto acceptEdits manual plan`.
- Working = state `starting` or `running`, counted over all sessions, manual ones too.
- Backstop: 3 failed auto starts in a row in one period stop starts until it ends; a successful start resets the count.
- Wake every minute and on settings change; nothing else.
- Migration numbering: SQL files are at 00009 and a Go migration uses version 10, so the new file was `00011_agent_trigger.sql`. It became `00012_agent_trigger.sql` when main took 00011 for the rate limit columns.
- Comments explain why. Files end with a newline. Commits in English, Conventional Commits.
- Before claiming a task done: `make ci` passes (run outside the sandbox).

## Review Focus

- Overlapping or touching windows (Mon 01:00-06:00 and Mon 03:00-08:00, or 01:00-03:00 and 03:00-05:00) behave as one period: a task tried at 02:00 is not retried at 03:00. Test in Task 2.
- A window past midnight seen from the next day (Fri 23:00-05:00 at Sat 02:00) is active, and Sat 05:00 is not. Test in Task 2.
- A chosen project whose `repo_path` directory was moved away is skipped without counting as a failure (otherwise three such tasks would trip the backstop). Test in Task 4.
- Settings with a deleted project ID still load and the ID is dropped. Test in Task 3.
- A PATCH that sends only `agent_auto_start` never runs the refine model probe, and an invalid `agent_auto_start` with a valid `pr_watch_minutes` changes nothing. Test in Task 5.

---

### Task 1: Session trigger and the auto-start records

**Files:**
- Create: `internal/store/migrations/00012_agent_trigger.sql` (00011 at first, renumbered on merge)
- Modify: `internal/model/agent.go` (AgentSession, NewAgentSession, trigger constants)
- Modify: `internal/store/agent.go` (`scanAgentSession`, `CreateAgentSession`)
- Modify: `internal/agent/manager.go` (`StartInput`, `Start` comment)
- Modify: `web/src/features/task-detail/Activity.tsx`
- Test: `internal/store/agent_test.go`, `internal/agent/manager_test.go`, `web/src/features/task-detail/Activity.test.tsx`

**Interfaces:**
- Produces: `model.AgentTriggerManual = "manual"`, `model.AgentTriggerSchedule = "schedule"`; `AgentSession.Trigger string` (json `trigger`); `NewAgentSession.Trigger string` ("" stored as `manual`); `agent.StartInput.Trigger string`.

- [x] **Step 1: Write failing store test `TestCreateAgentSessionScheduleTrigger`**: creating with `Trigger: model.AgentTriggerSchedule` returns `Trigger == "schedule"`, the task's activity has one row with `field == "agent_auto_start"` and `new_value == session ID` and no `agent_session` row, and the `agent_session.started` event payload has `"trigger": "schedule"`. Extend the existing create test to assert `Trigger == "manual"` and the `agent_session` activity when Trigger is empty.
- [x] **Step 2: Write failing manager test `TestStartScheduleTriggerComment`**: with the stub spawner, `Start(ctx, "fuda-auto-start", id, StartInput{Prompt: "x", Trigger: "schedule"})` leaves a comment starting with ``Auto-started agent session ` `` and the session has `Trigger == "schedule"`.
- [x] **Step 3: Write failing web test** in `Activity.test.tsx`: an activity `{field: "agent_auto_start", actor: "fuda-auto-start", new_value: "01X"}` renders `fuda-auto-start auto-started an agent session`.
- [x] **Step 4: Run them and see them fail**: `go test ./internal/store ./internal/agent -run 'Trigger' -race` and `pnpm --dir web test Activity`.
- [x] **Step 5: Implement.** Migration: `ALTER TABLE agent_sessions ADD COLUMN trigger TEXT NOT NULL DEFAULT 'manual';` with a Down that drops it, and a comment saying why (the scheduler finds its own starts after a restart). Store selects and inserts the column. The manager passes `in.Trigger` and uses `"Auto-started"` instead of `"Started"` when it is `schedule`. `describe()` in Activity.tsx gets the new field.
- [x] **Step 6: Run the tests and see them pass**, then `make openapi` (the session schema gains `trigger`).
- [x] **Step 7: Commit** `feat(agent): record whether a session was started by the scheduler`.

### Task 2: Window math

**Files:**
- Create: `internal/model/autostart.go` (types only in this task: `AutoStartWindow`)
- Create: `internal/autostart/window.go`
- Test: `internal/autostart/window_test.go`

**Interfaces:**
- Produces:
  - `type AutoStartWindow struct { Days []string \`json:"days"\`; Start string \`json:"start"\`; End string \`json:"end"\` }` in model.
  - `func ActivePeriod(windows []model.AutoStartWindow, now time.Time) (start, end time.Time, ok bool)`: the merged period containing `now`.
  - `func NextStart(windows []model.AutoStartWindow, now time.Time) (time.Time, bool)`: start of the next merged period after `now`.
  Windows are assumed valid (Task 3 validates).

- [x] **Step 1: Write failing table test `TestActivePeriod`** with `time.Local` set to `Asia/Tokyo` in the test, windows `[{all 7 days, 01:00, 06:00}, {mon-fri, 10:00, 18:00}]` and cases: Mon 01:00 active until Mon 06:00; Mon 06:00 not active; Mon 12:00 active until 18:00; Sat 12:00 not active; window `{fri, 23:00, 05:00}` at Sat 02:00 active from Fri 23:00 to Sat 05:00, at Sat 05:00 not active; overlap `{mon,01:00,06:00}+{mon,03:00,08:00}` at 02:00 gives 01:00-08:00; touching `{mon,01:00,03:00}+{mon,03:00,05:00}` at 02:00 gives 01:00-05:00.
- [x] **Step 2: Write failing `TestNextStart`**: at Sat 12:00 with the first set, next is Sun 01:00; with no windows, `ok == false`.
- [x] **Step 3: Run** `go test ./internal/autostart -race` and see them fail.
- [x] **Step 4: Implement**: build occurrences with `time.Date` in `now.Location()` for each day from now-1 day to now+8 days, sort by start, merge when `next.start <= cur.end`, then search. 9 days covers a window that started yesterday and a next start a week away.
- [x] **Step 5: Run and see them pass.**
- [x] **Step 6: Commit** `feat(autostart): compute auto start periods from weekly windows`.

### Task 3: The setting in the store

**Files:**
- Modify: `internal/model/autostart.go`
- Modify: `internal/agent/manager.go` (`PermissionModes = model.AgentPermissionModes`)
- Modify: `internal/store/settings.go`
- Test: `internal/model/autostart_test.go`, `internal/store/settings_test.go`

**Interfaces:**
- Produces in model:
  - `type AutoStartSettings struct { Enabled bool \`json:"enabled"\`; Windows []AutoStartWindow \`json:"windows"\`; MaxWorking int \`json:"max_working"\`; ProjectIDs []string \`json:"project_ids"\`; Prompt string \`json:"prompt"\`; Model string \`json:"model"\`; Effort string \`json:"effort"\`; PermissionMode string \`json:"permission_mode"\`; AppURL string \`json:"app_url"\` }`
  - `func DefaultAutoStartSettings() AutoStartSettings` (values from Global Constraints, empty non-nil slices).
  - `func (s AutoStartSettings) Validate() error` (plain message, no ErrInvalid).
  - `var AgentModels, AgentEfforts, AgentPermissionModes []string` (permission modes without "", as `agent.PermissionModes` was).
- Produces in store: `func (s *Store) AutoStartSettings(ctx) (model.AutoStartSettings, error)`, `func (s *Store) SetAutoStartSettings(ctx, actor string, in model.AutoStartSettings) error` (wraps Validate errors in `ErrInvalid`; key `agent_auto_start`).

- [x] **Step 1: Write failing `TestAutoStartSettingsValidate`** cases, each with the message substring: bad time `"25:00"`, a window without days, `start == end`, unknown day `"funday"`, `max_working` 0 and 11, unknown model/effort/mode, blank prompt with `enabled: true`; and blank prompt with `enabled: false` is valid.
- [x] **Step 2: Write failing `TestAutoStartSettingsRoundTrip`**: no row gives `DefaultAutoStartSettings()`; a saved value reads back equal; a saved project ID that is then deleted (create a project, save, delete it) is dropped on read; `SetAutoStartSettings` with an invalid value returns `ErrInvalid` and leaves the stored value.
- [x] **Step 3: Run** `go test ./internal/model ./internal/store -run AutoStart -race`, see them fail.
- [x] **Step 4: Implement**, following `SetRefineModel`'s upsert. Read drops IDs with `SELECT id FROM projects WHERE id IN (...)`.
- [x] **Step 5: Run and see them pass**, plus `go test ./internal/agent -race`.
- [x] **Step 6: Commit** `feat(store): store the agent auto start setting`.

### Task 4: Store queries and the scheduler

**Files:**
- Modify: `internal/model/autostart.go` (`AutoStartCandidate`, `AutoStartStatus`)
- Modify: `internal/store/agent.go`
- Create: `internal/autostart/scheduler.go`
- Test: `internal/store/agent_test.go`, `internal/autostart/scheduler_test.go`

**Interfaces:**
- Consumes: Task 1 trigger, Task 2 `ActivePeriod`/`NextStart`, Task 3 settings.
- Produces in model:
  - `type AutoStartCandidate struct { DisplayID DisplayID; Title string; Prefix string; RepoPath string }`
  - `type AutoStartStatus struct { State string \`json:"state" enum:"off,active,stopped,waiting,unavailable"\`; Until *time.Time \`json:"until"\`; Next *time.Time \`json:"next"\`; Working int \`json:"working"\`; MaxWorking int \`json:"max_working"\`; Reason string \`json:"reason"\` }`. `waiting` is outside any period, `stopped` is a period stopped by the usage limit or the backstop (Reason `usage limit reached` or `3 auto starts failed in a row`).
- Produces in store:
  - `func (s *Store) WorkingAgentSessions(ctx) (int, error)`
  - `func (s *Store) AutoStartCandidates(ctx, projectIDs []string, triedSince time.Time) ([]model.AutoStartCandidate, error)`: spec 3.3 order (`CASE WHEN priority='' THEN 1 ELSE 0 END, priority, rank, prefix, number`), only `todo` category, project `repo_path` not null, no session in starting/running/requires_action/idle, no `trigger='schedule'` session with `created_at >= triedSince`.
  - `func (s *Store) AgentRateLimitRejectedSince(ctx, since time.Time) (bool, error)`: an `agent_events` row with `type = 'rate_limit_event'`, `json_extract(payload, '$.rate_limit_info.status') = 'rejected'`, `created_at >= formatTime(since)`.
- Produces in autostart:
  - `type Store interface` with the three queries above, `AutoStartSettings` and `AddComment`.
  - `type Starter interface { Start(ctx context.Context, actor string, id model.DisplayID, in agent.StartInput) (*model.AgentSession, error) }`
  - `const Actor = "fuda-auto-start"`
  - `func New(st Store, starter Starter, unavailable func() string, now func() time.Time) *Scheduler`
  - `func (s *Scheduler) Tick(ctx context.Context)`, `func (s *Scheduler) Run(ctx context.Context, every time.Duration)`, `func (s *Scheduler) Wake()`, `func (s *Scheduler) Status(ctx context.Context) (model.AutoStartStatus, error)`.

- [x] **Step 1: Write failing store tests**: `TestAutoStartCandidates` (P1 before P2 before none, rank inside a priority, backlog/waiting/in_progress excluded, project without repo_path excluded, a task with an idle session excluded, a task with a failed manual session included, a task with a failed `schedule` session created after `triedSince` excluded and before it included, other projects excluded); `TestWorkingAgentSessions` (starting and running count, requires_action and idle do not); `TestAgentRateLimitRejectedSince` (rejected after since true, before since false, allowed-only false; use `AppendAgentEvents`).
- [x] **Step 2: Write failing scheduler tests** with a fake store, fake starter and fixed clock (`Asia/Tokyo`, inside Mon 01:00-06:00 unless stated):
  - `TestTickStartsUpToMax`: max 2, 1 manual working, 3 candidates: starts exactly 1, with actor `fuda-auto-start`, `Trigger: "schedule"`, the configured model/effort/mode, and the prompt `{id} をやって` rendered to `FUDA-1 をやって`.
  - `TestTickRendersURL`: template `{title} {url}` with `app_url` `https://h/fuda/` and prefix `FUDA` gives `T https://h/fuda/p/FUDA/tasks/FUDA-1`.
  - `TestTickOutsideWindow`, `TestTickDisabled`, `TestTickUnavailable`: start nothing.
  - `TestTickTriedOnce`: a candidate whose start fails is not started on the next tick, and a comment `Auto start failed: <err>` is added with actor `fuda-auto-start`.
  - `TestTickBackstop`: three failing starts stop the period (status `stopped`, reason `3 auto starts failed in a row`); a success between failures resets the count.
  - `TestTickRateLimit`: rejected since period start starts nothing, status `stopped` with `usage limit reached`.
  - `TestTickSkipsMissingRepo`: a candidate whose `RepoPath` does not exist is not started and does not count to the backstop.
  - `TestStatus`: `waiting` with `Next` outside windows, `active` with `Until`, `Working`, `MaxWorking` inside, `off` when disabled, `unavailable` with the reason.
- [x] **Step 3: Run** `go test ./internal/store ./internal/autostart -race`, see them fail.
- [x] **Step 4: Implement.** In-memory state keyed by the period start: tried task IDs, consecutive failures, stopped reason; reset when the period start changes. Tick loops: count working, stop at max, fetch candidates with `triedSince = period start`, skip tried and missing-repo ones, start one, re-count. Prompt rendering mirrors `web/src/lib/launchText.ts` (one-pass replace of `{id}`, `{title}`, `{url}`; URL is `strings.TrimSuffix(app_url, "/") + "/p/<prefix>/tasks/<id>"`). Log each start, skip and stop with `slog.Info`. `Run` ticks on a ticker and on `Wake`'s buffered channel of size 1.
- [x] **Step 5: Run and see them pass.**
- [x] **Step 6: Commit** `feat(autostart): start agents on todo tasks inside auto start periods`.

### Task 5: Settings API and server wiring

**Files:**
- Modify: `internal/model/refine.go` (`Settings`, `UpdateSettingsInput`)
- Modify: `internal/server/api_settings.go`, `internal/server/server.go` (Options)
- Modify: `internal/cli/server.go`
- Test: `internal/server/api_settings_test.go`

**Interfaces:**
- Consumes: Task 3 store functions, Task 4 `Scheduler`.
- Produces: `Settings.AgentAutoStart model.AutoStartSettings` (json `agent_auto_start`), `Settings.AgentAutoStartStatus model.AutoStartStatus` (json `agent_auto_start_status`), `UpdateSettingsInput.AgentAutoStart *model.AutoStartSettings` (json `agent_auto_start,omitempty`); `server.Options.AutoStart` of interface `interface{ Status(ctx) (model.AutoStartStatus, error); Wake() }` (nil allowed: status `off`).

- [x] **Step 1: Write failing tests**: GET returns the default object and a status; PATCH with only `agent_auto_start` saves it, returns it, calls `Wake`, and does not call the refine runner's `CheckModel` (use the existing gate runner and assert no call); PATCH with an invalid `agent_auto_start` plus `pr_watch_minutes: 5` is 422 and the watch time is unchanged.
- [x] **Step 2: Run** `go test ./internal/server -run Settings -race`, see them fail.
- [x] **Step 3: Implement.** The handler validates `agent_auto_start` first (422 via `ErrInvalid`), then calls the refine manager for the other fields, then saves the auto start setting and wakes the scheduler. GET adds both new fields to the refine manager's result. In `runServer`, build `autostart.New(st, agentMgr, <the server's agentUnavailable logic>, time.Now)`, `go sched.Run(sigCtx, time.Minute)`, and pass it as `Options.AutoStart`. The unavailable function needs the same token/stub/reason rule as `server.agentUnavailable`; expose it so both use one function rather than copying it.
- [x] **Step 4: Run** the tests, then `make openapi` and `go test ./... -race`.
- [x] **Step 5: Commit** `feat(server): read and change the agent auto start setting`.

### Task 6: Preferences form

**Files:**
- Create: `web/src/features/preferences/AutoStartSection.tsx`
- Modify: `web/src/features/preferences/ServerSection.tsx` (render it), `PreferencesScreen.module.css` if needed
- Test: `web/src/features/preferences/AutoStartSection.test.tsx`, handlers in `web/src/test/handlers.ts`

**Interfaces:**
- Consumes: `useSettings`, `useUpdateSettings`, `useProjects`, `MODELS`/`EFFORTS`/`MODES` from `features/agent/choices.ts`, `appUrl` from `lib/base.ts`, the generated schema types.

- [x] **Step 1: Write failing tests**: the toggle "Start agents on Todo tasks automatically"; "Add window" adds a row with weekday toggles Mon to Sun and start/end inputs, and the remove button removes it; a project without a repository path is a disabled checkbox labeled "No repository path"; saving sends the whole `agent_auto_start` object with `app_url === appUrl("/")`; a 422 message from the server is shown with `role="alert"`; the status line reads `Active until 06:00, 1 of 2 working`, `Stopped until 06:00: usage limit reached`, `Next window: Mon 01:00`, `Agent sessions are not available: <reason>`, `Off`.
- [x] **Step 2: Run** `pnpm --dir web test AutoStartSection`, see them fail.
- [x] **Step 3: Implement** as its own form and mutation, like `WatchField` (draft state synced from the query, `noValidate`, server message shown). Times use `<input type="time">`. Status times are formatted in the browser's zone as `HH:MM`, the next window with a short weekday.
- [x] **Step 4: Run and see them pass**, then `make web-lint`.
- [x] **Step 5: Commit** `feat(web): edit agent auto start in Preferences`.

### Task 7: Documentation and full check

**Files:**
- Modify: `AGENTS.md` (Status: one paragraph naming the spec and this plan)
- Modify: `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` (4.7: one sentence that starts can also come from the scheduler, pointing at the auto start design)
- Modify: this plan (tick the boxes)

- [x] **Step 1: Update the two documents.**
- [x] **Step 2: Run** `make ci` outside the sandbox. Expected: Go lint, Go test, web lint, web test and openapi-check all pass.
- [x] **Step 3: Run** `make preview TASK=<task ID>` with the stub agent and check by hand: set a window that covers now, choose the project, move a task to Todo, and see it start within a minute with the auto start activity.
- [x] **Step 4: Commit** `docs: record agent auto start`.
