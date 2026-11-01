# Agent Auto Resume Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A session whose turn ended on the Claude usage limit gets a resume time, and the server sends a fixed message after the reset, in Priority view order and within the auto start's working limit.

**Architecture:** The store detects the limit while appending events (`AppendAgentEvents`) and keeps `resume_at` and `resume_count` on `agent_sessions`. A new `internal/autoresume` loop, built like `internal/autostart`, wakes every minute, picks due sessions and resumes them through `agent.Manager.Send`. The setting follows the agent defaults pattern (config, environment, Preferences through the refine manager's settings API). The web client shows a card in the Agent tab and a time next to the list badge. The server's Web Push notifier gets two new notification texts.

**Tech Stack:** Go 1.26, SQLite (`modernc.org/sqlite`), goose, Huma v2, React 19 + TypeScript, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-agent-auto-resume-design.md`

## Global Constraints

- Margin: 3 minutes after the reset time. A reset time in the past gives now plus 3 minutes.
- At most 3 auto resumes in a row without a successful turn.
- Resume message, verbatim: `The usage limit has reset. Continue where you left off.`
- Actor of everything the resumer writes: `fuda-auto-resume`.
- Comments, verbatim: `Auto resume stopped: the usage limit was hit 3 times in a row.` and `Auto resume failed: <reason>`.
- Working means state `starting` or `running`. The limit is `agent_auto_start.max_working`, whether auto start is on or not.
- Order of due sessions: the task's priority (P0 to P3, then none), then rank, then project prefix, then number (as `AutoStartCandidates`).
- A resume is sent only to sessions in `idle`, `stopped` or `failed`.
- Setting: stored `agent_auto_resume` wins over `FUDA_AGENT_AUTO_RESUME`, which wins over `[agent] auto_resume`. Default `true`.
- While off: nothing is recorded, nothing is sent, and every API field carrying a resume time is null. Stored resumes stay.
- Web copy, verbatim: `Usage limit reached`, `Resumes automatically at <time> (in <duration>).`, `Waiting for a free slot (<n> of <max> working).`, `Waiting for a free slot.`, `Cancel auto-resume`, `Resume agents after the usage limit resets`, push titles `Usage limit: <ID>` and `Resumed: <ID>`, body `<title> · resumes at <time>`.
- No task IDs in code, comments, commits or docs of this repository.
- Migration number: the next free one (`00016` today). Renumber if `main` gains one before merge.

## Review Focus

1. A rejected `rate_limit_event` followed by a successful `result` (the turn went on): `resume_at` must end cleared. Pinned in Task 1.
2. Events resent by the host after a failure (same seq): they must not set a resume twice or revive a cleared one. Pinned in Task 1 (only inserted events act).
3. A resume due while the owner has the Agent tab open and sends a message at the same minute: the owner's message wins, no second message goes in. Pinned in Task 3 (`TakeAgentResume` checks `resume_at` inside the transaction).
4. A `resets at` text in a zone other than the server's, and one at a time earlier than the event's (next day). Pinned in Task 1.
5. Auto resume turned off while resumes are pending, then on again: pending ones go, nothing new was recorded meanwhile. Pinned in Tasks 1 and 3.

---

### Task 1: Store detects the limit and keeps the resume time

**Files:**
- Create: `internal/store/migrations/00016_agent_resume.sql`
- Create: `internal/store/agent_resume.go`, `internal/store/agent_resume_test.go`
- Modify: `internal/store/agent.go` (`agentSessionCols`, `scanAgentSession`, `AppendAgentEvents`, `UpdateAgentSession`)
- Modify: `internal/store/settings.go` (the setting)
- Modify: `internal/model/agent.go` (`AgentSession.ResumeAt`)

**Interfaces:**
- Produces:
  - Columns `agent_sessions.resume_at TEXT NOT NULL DEFAULT ''`, `resume_count INTEGER NOT NULL DEFAULT 0`.
  - `model.AgentSession.ResumeAt *time.Time \`json:"resume_at" doc:"When the server resumes the session after the usage limit, null when none is pending or auto resume is off"\``
  - `const store.AgentResumeMargin = 3 * time.Minute`
  - `func parseLimitReset(text string, at time.Time) (time.Time, bool)` in `agent_resume.go`.
  - `func (s *Store) SetAgentAutoResumeDefault(v bool)` (config value, set once at startup, held in an `atomic.Bool`, default true).
  - `func (s *Store) AgentAutoResume(ctx context.Context) (stored *bool, effective bool, err error)`
  - `func (s *Store) SetAgentAutoResume(ctx context.Context, actor string, v bool) error` (settings key `agent_auto_resume`, value `true`/`false`).

- [ ] **Step 1: Write the failing tests** in `agent_resume_test.go`:
  - `TestParseLimitReset`: table with `at` = 2026-11-01T13:00:00+09:00:
    - `"Claude usage limit reached|resets at 3pm (Asia/Tokyo)"` → 2026-11-01T15:00+09:00, true
    - `"... resets at 3:30pm (Asia/Tokyo)"` → 15:30 the same day
    - `"... resets at 15:00 (Asia/Tokyo)"` → 15:00
    - `"... resets at 11am (Asia/Tokyo)"` → 2026-11-02T11:00+09:00 (next day)
    - `"... resets at 3pm (America/New_York)"` → 2026-11-01T15:00:00-05:00 (daylight saving time ends that morning, so the zone's offset on the reset date must be used)
    - `"... resets at 3pm (Mars/Base)"`, `"usage limit reached"`, `"resets at noon (Asia/Tokyo)"` → false
  - `TestAppendRejectedRateLimitSetsResume`: append the `rate_limit_rejected.jsonl` fixture line → `GetAgentSession().ResumeAt` = `resetsAt` (1793422800) + 3 min. With `resetsAt` in the past → within a second of now + 3 min.
  - `TestAppendLimitResultSetsResumeWhenUnset`: a `result/success` with `is_error: true` and the refine fixture text → resume at 15:00 Asia/Tokyo + 3 min after the event's `created_at`. When a rejected event already set one, the result does not change it. Unparsable text leaves it nil.
  - `TestAppendClearsResume`: after a rejected event, each of these clears `ResumeAt`: an `owner` `user` event, an `owner` `control_response` event, a `claude` `result/success` without `is_error`. A `host/exit` (state becomes `stopped`) and a host exit while running (`failed`) do not.
  - `TestAppendResentEventDoesNotReviveResume`: rejected event seq 5, owner `user` seq 6 (cleared), resend seq 5 → still nil.
  - `TestResumeCountResets`: set `resume_count` to 2 with SQL, append a successful `result` → 0. An owner `user` event leaves it.
  - `TestFinishedClearsResume`: `UpdateAgentSession` with state `finished` → nil.
  - `TestAutoResumeOff`: `SetAgentAutoResume(false)`, append a rejected event → nil, and the column stays empty. With a resume stored before turning off, `GetAgentSession` reports nil while off and the time again after `SetAgentAutoResume(true)`.
  - `TestAgentAutoResumeSetting`: unset → `(nil, true)`. `SetAgentAutoResumeDefault(false)` → `(nil, false)`. Stored true over default false → `(&true, true)`.

- [ ] **Step 2: Run** `go test ./internal/store/ -run 'ParseLimitReset|Resume' -race`. Expected: FAIL (undefined names).

- [ ] **Step 3: Implement.**
  - Migration with Up and Down (`DROP COLUMN`), as `00011_agent_rate_limit.sql`.
  - `parseLimitReset`: regexp `resets at (\d{1,2})(?::(\d{2}))?\s*(am|pm)?\s*\(([^)]+)\)`, `time.LoadLocation` on the zone, the first such wall time strictly after `at` in that zone.
  - `AppendAgentEvents`: read the effective setting once per call (inside the transaction from `settings`, falling back to the atomic default). Act only on events that were inserted (after the `RowsAffected` check), in seq order, keeping `resumeAt`/`resumeCount` in local variables and writing them in the final `UPDATE`. Rules as in spec 4.1 and 4.2. Reuse the payload parsing of the existing `rate_limit_event` branch for `resetsAt` (float seconds).
  - `UpdateAgentSession`: setting state `finished` also sets `resume_at = ''`.
  - `scanAgentSession` reads `resume_at` into `ResumeAt`. Queries that build sessions pass the effective setting so a disabled feature yields nil (a `CASE WHEN ? THEN resume_at ELSE '' END` in `agentSessionCols`'s place, or nil-ing after scan, implementer's choice).

- [ ] **Step 4: Run** the same command. Expected: PASS. Then `go test -race ./internal/store/`.

- [ ] **Step 5: Commit** `feat(store): record when a session can resume after the usage limit`.

### Task 2: Store reads and writes for the resumer, and the list fields

**Files:**
- Modify: `internal/store/agent_resume.go` (+ test), `internal/store/agent.go` (`AgentAttention`), `internal/store/task.go` (`taskCols`, `scanTask`)
- Modify: `internal/model/agent.go` (`AgentAttention.ResumeAt`, new `AgentResumeCandidate`), `internal/model/model.go` (`Task.AgentResumeAt`)

**Interfaces:**
- Consumes: Task 1 columns and effective setting.
- Produces:
  - `type model.AgentResumeCandidate struct { SessionID string; Task DisplayID; ResumeAt time.Time }`
  - `func (s *Store) DueAgentResumes(ctx context.Context, now time.Time) ([]model.AgentResumeCandidate, error)`: sessions with `resume_at` at or before `now`, in the Global Constraints order. Empty when the setting is off.
  - `type store.ResumeOutcome int` with `ResumeSend`, `ResumeGone` (not due any more, or cleared because the state is not idle/stopped/failed), `ResumeExhausted` (cleared because `resume_count` reached `maxCount`).
  - `func (s *Store) TakeAgentResume(ctx context.Context, sessionID string, now time.Time, maxCount int) (ResumeOutcome, error)`: one transaction, spec 4.3 step 1.
  - `func (s *Store) ClearAgentResume(ctx context.Context, sessionID string) error`: clears `resume_at`, sets `resume_count` to 0. `ErrNotFound` for an unknown session.
  - `model.AgentAttention.ResumeAt *time.Time \`json:"resume_at"\``, `model.Task.AgentResumeAt *time.Time \`json:"agent_resume_at" required:"false"\`` for the same session as `agent_state`.

- [ ] **Step 1: Write the failing tests:**
  - `TestDueAgentResumesOrder`: four tasks P2, P0, none, P0 with a later rank, all due → order P0, P0 (later rank), P2, none. A session not yet due is left out. Setting off → empty.
  - `TestTakeAgentResume`: idle due → `ResumeSend`, `resume_at` cleared, count 1. Not due → `ResumeGone`, unchanged. `running` due → `ResumeGone`, cleared. Count already 3 with `maxCount` 3 → `ResumeExhausted`, cleared, count unchanged. A second call after a send → `ResumeGone`.
  - `TestClearAgentResume`: clears time and count. Unknown ID → `ErrNotFound`.
  - `TestAttentionAndTaskListResumeAt`: an idle session with a resume → attention item and task list item carry the time. Setting off → both null.

- [ ] **Step 2: Run** `go test ./internal/store/ -run 'DueAgentResumes|TakeAgentResume|ClearAgentResume|ResumeAt' -race`. Expected: FAIL.

- [ ] **Step 3: Implement.** Share the `ORDER BY` of `AutoStartCandidates` as a constant. Task list: add a second correlated subquery next to the `agent_state` one, returning `resume_at` of the same row.

- [ ] **Step 4: Run** the command, then `go test -race ./internal/store/`. Expected: PASS.

- [ ] **Step 5: Commit** `feat(store): list due resumes and expose the resume time`.

### Task 3: The resumer loop

**Files:**
- Create: `internal/autoresume/resumer.go`, `internal/autoresume/resumer_test.go`
- Modify: `internal/cli/server.go` (start it next to `autostart`)
- Modify: `internal/agent/manager.go` (`Interrupt` clears the resume)

**Interfaces:**
- Consumes: Task 2 store methods, `store.AutoStartSettings`, `store.WorkingAgentSessions`, `store.AddComment`, `agent.Manager.Send(ctx, sessionID, text string) error`.
- Produces:
  - `const autoresume.Actor = "fuda-auto-resume"`, `const autoresume.Message = "The usage limit has reset. Continue where you left off."`, `const autoresume.MaxInARow = 3`
  - `type Store interface` with the store methods used (fakeable, `var _ Store = (*store.Store)(nil)`), `type Sender interface { Send(ctx context.Context, sessionID, text string) error }`
  - `func New(st Store, sender Sender, unavailable func() string, now func() time.Time) *Resumer`
  - `func (r *Resumer) Tick(ctx context.Context)`, `func (r *Resumer) Run(ctx context.Context, every time.Duration)`

- [ ] **Step 1: Write the failing tests** with a fake store and sender, as `internal/autostart/scheduler_test.go` does:
  - `TestTickResumesDueInOrderUpToMax`: three due, `max_working` 2, 0 working → two sends, in order, each with `Message`. A fake that counts each send as working.
  - `TestTickWaitsForSlot`: 1 working of 1 → no send. Next tick with 0 working → one send.
  - `TestTickIgnoresAutoStartEnabled`: auto start disabled, outside every window → still sends.
  - `TestTickExhausted`: `TakeAgentResume` returns `ResumeExhausted` → no send, one comment by `Actor` with the stopped text.
  - `TestTickSendError`: sender returns an error `worktree gone` → comment `Auto resume failed: worktree gone`, no retry on the next tick.
  - `TestTickUnavailable`: `unavailable()` non-empty → nothing.
  - `TestTickGoneSkipped`: `ResumeGone` → no send, no comment, the next candidate is tried.
- Manager: `TestInterruptClearsResume` in `internal/agent/manager_test.go`.

- [ ] **Step 2: Run** `go test ./internal/autoresume/ ./internal/agent/ -race`. Expected: FAIL.

- [ ] **Step 3: Implement.** One tick: read settings and working count, then for each due candidate while `working < max`: `TakeAgentResume(ctx, id, now, MaxInARow)`, then `Send`, `working++`. Log a session waiting for a slot once per resume time at info level. In `server.go`: `st.SetAgentAutoResumeDefault(cfg.Agent.AutoResume)` before anything runs (Task 4 adds the field; until then pass `true`), then `go autoresume.New(st, agentMgr, <same unavailable func as autostart>, time.Now).Run(sigCtx, time.Minute)`. `Manager.Interrupt` calls `st.ClearAgentResume` before queueing.

- [ ] **Step 4: Run** the command, then `go test -race ./...`. Expected: PASS.

- [ ] **Step 5: Commit** `feat(agent): resume sessions after the usage limit resets`.

### Task 4: Config, settings API and cancel endpoint

**Files:**
- Modify: `internal/config/config.go` (+ test), `README.md` (config table)
- Modify: `internal/model/refine.go` (`Settings`, `UpdateSettingsInput`), `internal/refine/manager.go` (`Config`, `Settings`, `UpdateSettings`), `internal/cli/server.go`
- Modify: `internal/server/api_agent.go` (+ `api_agent_test.go`), `internal/server/` settings tests
- Regenerate: `web/openapi.json`, `web/src/api/schema.d.ts` (`make openapi`)

**Interfaces:**
- Produces:
  - `config.Agent.AutoResume bool \`toml:"auto_resume"\``, default true, `FUDA_AGENT_AUTO_RESUME` parsed like `FUDA_AGENT_STUB`.
  - `model.Settings.AgentAutoResume *bool \`json:"agent_auto_resume"\``, `AgentAutoResumeDefault bool \`json:"agent_auto_resume_default"\``.
  - `model.UpdateSettingsInput.AgentAutoResume *bool \`json:"agent_auto_resume,omitempty"\``. A stored value cannot be cleared through the API (spec 4.8).
  - `DELETE /api/v1/agent-sessions/{sid}/auto-resume`, operation `cancel-agent-auto-resume`, 204, 404 unknown. Goes through `s.agentGate()` like the other session endpoints, calls `ClearAgentResume`, then `Manager.Notify(sid)`.

- [ ] **Step 1: Write the failing tests:**
  - Config: default true, `[agent] auto_resume = false` → false, `FUDA_AGENT_AUTO_RESUME=0` over a true file → false, `=maybe` → error naming the variable.
  - Settings: `GET` returns `agent_auto_resume: null` and the default, `PATCH {"agent_auto_resume": false}` → stored false, effective off (a session with a resume then reports `resume_at: null`). PATCH runs no probe.
  - Endpoint: DELETE on a session with a resume → 204, `GET` session `resume_at` null. Unknown → 404.

- [ ] **Step 2: Run** `go test ./internal/config/ ./internal/server/ ./internal/refine/ -race`. Expected: FAIL.

- [ ] **Step 3: Implement**, replace the Task 3 placeholder with `cfg.Agent.AutoResume`, run `make openapi`, add the README row next to `FUDA_AGENT_MODE`.

- [ ] **Step 4: Run** the command, then `make test` and `make openapi-check`. Expected: PASS, no diff.

- [ ] **Step 5: Commit** `feat(server): auto resume setting and cancel endpoint`.

### Task 5: Stub claude hits the limit

**Files:**
- Modify: `internal/agent/stubclaude/stub.go` (+ its test)
- Modify: `internal/server/api_agent_test.go` or the existing stub end to end test file

**Interfaces:**
- Produces: a message containing `STUB-LIMIT` makes the stub emit a `rate_limit_event` shaped like `rate_limit_rejected.jsonl` with `resetsAt` = now + 1 hour, then an assistant text `Claude usage limit reached|resets at <h>pm (UTC)` and a `result/success` with `is_error: true` carrying the same text, then wait for the next message like any idle turn.

- [ ] **Step 1: Write the failing test:** the stub's test sees the three lines in order. A server test with the stub: start a session, send `STUB-LIMIT`, wait for idle, `resume_at` is about now + 63 minutes.
- [ ] **Step 2: Run** `go test ./internal/agent/stubclaude/ ./internal/server/ -race`. Expected: FAIL.
- [ ] **Step 3: Implement** a `case strings.Contains(text, "STUB-LIMIT")` next to `STUB-FAIL`.
- [ ] **Step 4: Run** the command. Expected: PASS.
- [ ] **Step 5: Commit** `test(agent): stub claude can hit the usage limit`.

### Task 6: Web: Agent tab card, list time, Preferences toggle

**Files:**
- Create: `web/src/features/agent/ResumeCard.tsx`, `ResumeCard.module.css`, `ResumeCard.test.tsx`
- Modify: `web/src/features/agent/AgentTab.tsx` (render the card after `Timeline` while `live.resume_at` is set)
- Modify: `web/src/features/tasks/TaskRow.tsx` (+ `TaskList.test.tsx`)
- Modify: `web/src/features/preferences/ServerSection.tsx` (+ test)
- Modify: `web/src/api/mutations.ts` (`useCancelAgentResume(sessionId)`)
- Create: `web/src/lib/resumeTime.ts` (+ test)
- Modify: `web/e2e/agent.spec.ts`

**Interfaces:**
- Produces:
  - `formatResumeTime(at: Date, now: Date): string`: `15:03` today, `11/3 15:03` otherwise (browser locale's numeric month/day, 24 hour `HH:MM`).
  - `formatUntil(at: Date, now: Date): string`: `1 h 42 min`, `42 min`, `less than a minute`.
  - `<ResumeCard session={AgentSession} now?={Date} />`
  - `useCancelAgentResume(sessionId: string)`: DELETE, then invalidates the task and `["tasks"]`.

- [ ] **Step 1: Write the failing tests:**
  - `resumeTime.test.ts`: the formats above, including the next day and exactly now.
  - `ResumeCard.test.tsx`: future time → `Usage limit reached` and `Resumes automatically at 15:03 (in 1 h 42 min).`. Past time with settings status `working: 1, max_working: 1` → `Waiting for a free slot (1 of 1 working).`, without settings → `Waiting for a free slot.`. Clicking `Cancel auto-resume` sends the DELETE.
  - Task list: a row with `agent_resume_at` today shows `Your turn` and `⏱ 15:03`, with a `title` of the full date and time. Another day → `⏱ 11/3 15:03`. Null → no time.
  - Preferences: the toggle shows the effective value (stored, else default), saving sends `{agent_auto_resume: false}`.
  - e2e: start a stub session, send `STUB-LIMIT`, the card and the list time appear, `Cancel auto-resume` removes both.
- [ ] **Step 2: Run** `pnpm --dir web exec vitest run src/features/agent src/features/tasks src/features/preferences src/lib`. Expected: FAIL.
- [ ] **Step 3: Implement.** The card uses the timeline card styles. The list time sits right of `AgentBadge` in `TaskRow`. The working numbers come from the settings query's `agent_auto_start_status`.
- [ ] **Step 4: Run** the vitest command, `make web-lint`, then `make web-e2e`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): show and cancel a pending auto resume`.

### Task 7: Push notifications for the limit and the resume

Notifications are sent by the server since Web Push (`docs/superpowers/specs/2026-11-01-fuda-web-push-design.md`): the store computes the attention item before and after each write (`attentionOf`, `pushDue`) and hands due ones to `internal/push`, which builds the payload. Spec 4.9 is implemented there, not in the web client.

**Files:**
- Modify: `internal/store/agent.go` (`pushDue`), `internal/store/agent_resume.go` (`TakeAgentResume` notifies) (+ `internal/store/agent_push_test.go`)
- Modify: `internal/model/agent.go` (`AgentAttention.Resumed`)
- Modify: `internal/push/payload.go` (+ `payload_test.go`)

**Interfaces:**
- Consumes: `AgentAttention.ResumeAt` (Task 2), `TakeAgentResume` (Task 2).
- Produces: `model.AgentAttention.Resumed bool \`json:"-"\`` (set only on the event `TakeAgentResume` hands to the notifier when it returns `ResumeSend`).

- [ ] **Step 1: Write the failing tests:**
  - `pushDue`: `your_turn` without `ResumeAt` to the same session `your_turn` with `ResumeAt` → due (the `result` came before the time was known). Same `ResumeAt` again → not due. A different `ResumeAt` → due.
  - Store: appending a rejected event and an error `result` to a running session pushes exactly one event, with `ResumeAt` set. `TakeAgentResume` returning `ResumeSend` pushes one event with `Resumed: true`. `ResumeGone` and `ResumeExhausted` push nothing.
  - `NewPayload`: `your_turn` with `ResumeAt` 2026-11-01T06:03Z and the process zone set to Asia/Tokyo in the test → title `Usage limit: FUD-1`, body `T · resumes at 15:03`, tag `agent-s1-limit-<unix seconds>`. Another day → `resumes at 11/3 15:03`. `Resumed: true` → title `Resumed: FUD-1`, body `T`, tag `agent-s1-resumed-<unix seconds of now>` or another tag unique per resume. `failed` with `ResumeAt` → `Failed: FUD-1` as today.
- [ ] **Step 2: Run** `go test ./internal/store/ ./internal/push/ -race`. Expected: FAIL.
- [ ] **Step 3: Implement.** Times in the payload use the server's local zone (the owner's machine). `TakeAgentResume` loads the attention item of the session's task inside its transaction and notifies after the commit, as `AppendAgentEvents` does.
- [ ] **Step 4: Run** the command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(push): notify on the usage limit and on an auto resume`.

### Task 8: Docs and full check

**Files:**
- Modify: `AGENTS.md` (Status paragraph: spec and plan of this feature)
- Modify: `docs/superpowers/specs/2026-11-01-fuda-agent-auto-resume-design.md` only if the build changed a decision

- [ ] **Step 1:** Update the docs.
- [ ] **Step 2: Run** `make ci`. Expected: every target passes.
- [ ] **Step 3: Commit** `docs: record agent auto resume`.
