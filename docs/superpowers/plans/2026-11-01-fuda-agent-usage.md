# fuda agent usage meters Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Show the shown session's context usage and the account's 5-hour and weekly plan usage in the Agent tab's activity bar, always visible.

**Architecture:** The host stops dropping allowed `rate_limit_event`. The store keeps the newest `rate_limit_info` with `unifiedWindows` on the session row (seq-guarded) and inserts only non-allowed ones into `agent_events`. A read-only endpoint returns the newest value across sessions. The web computes context usage from the session's stored events and renders three meters on the right of an always-shown `ActivityBar`.

**Tech Stack:** Go 1.26, SQLite (modernc) + goose, Huma v2, React 19 + TypeScript, TanStack Query, Radix Popover, msw + vitest.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-agent-usage-design.md` (refines `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` 4.2 and 4.8, both already updated).

## Global Constraints

- Columns on `agent_sessions`: `rate_limit` TEXT NOT NULL DEFAULT '', `rate_limit_at` TEXT NOT NULL DEFAULT '', `rate_limit_seq` INTEGER NOT NULL DEFAULT 0. SQL migration `internal/store/migrations/00011_agent_rate_limit.sql` (10 is the Go migration in `migrate.go`).
- Endpoint `GET /api/v1/agent-sessions/rate-limit`, operation ID `get-agent-rate-limit`, no token check (like `/attention`). Body: `{"received_at": RFC3339|null, "five_hour": Window|null, "seven_day": Window|null}`, `Window = {"utilization": 0.08, "resets_at": RFC3339, "status": "allowed"}`. `utilization` stays a fraction.
- Context = `input_tokens + cache_creation_input_tokens + cache_read_input_tokens` of the newest top-level (`parent_tool_use_id` null) `assistant` event's `message.usage`, over `modelUsage[message.model].contextWindow` of the newest `result` that has `modelUsage` (fallback: the largest `contextWindow` in it). Never `result.usage`.
- Colors: context warn ≥ 70%, danger ≥ 80%; 5h/7d warn ≥ 80%, danger ≥ 90%.
- Labels (English): `Ctx 74%`, `5h 92%`, `7d 41%`, `—` when unknown or expired. Details: `148,230 / 1,000,000 tokens`, `Resets 14:00` / `Resets Thu 9:00`, `Updated 12 min ago`, `Reset at 14:00, no newer value yet`, `No usage reported yet`.
- Plan usage query: refetch every 60 s while the tab is open and on turn end; the bar re-renders at least once a minute.
- No fuda task IDs in files, commits, branches or PRs. Comments explain why. Files end with a newline.
- `make ci` passes at the end of every task.

## Review Focus

- A host restart after the last stored thing was a skipped allowed event: the next rate limit event (seq reused otherwise) must still update. Pinned in Task 1 (`LastSeq` test).
- A resent batch must not move `rate_limit_at` (an old session would win "newest"). Pinned in Task 1.
- A window whose `resets_at` passed while the tab stays open must turn to `—` without a reload. Pinned in Task 4 (fake timers).
- Subagent `assistant` events (with `parent_tool_use_id`) must not drive the context number. Pinned in Task 3.
- A `rejected` event stays in the conversation timeline as before. Pinned in Task 1 (inserted count and `AgentEvents`).

---

### Task 1: Store keeps the newest rate limit on the session

**Files:**
- Create: `internal/store/migrations/00011_agent_rate_limit.sql`
- Modify: `internal/store/agent.go` (`AppendAgentEvents`, `AgentHostInfo`, new `LatestAgentRateLimit`)
- Modify: `internal/model/agent.go` (new types)
- Test: `internal/store/agent_test.go`

**Interfaces:**
- Produces:
  ```go
  // model
  type RateLimitWindow struct {
      Utilization float64   `json:"utilization" doc:"Fraction of the window used, 0.08 = 8%"`
      ResetsAt    time.Time `json:"resets_at"`
      Status      string    `json:"status"`
  }
  type AgentRateLimit struct {
      ReceivedAt *time.Time       `json:"received_at"`
      FiveHour   *RateLimitWindow `json:"five_hour"`
      SevenDay   *RateLimitWindow `json:"seven_day"`
  }
  // store
  func (s *Store) LatestAgentRateLimit(ctx context.Context) (model.AgentRateLimit, error)
  ```

- [x] **Step 1: Write the failing tests** in `internal/store/agent_test.go`, reusing `newSession`, `mustAppend`, `claudeEvent`. Payload helper: `rateLimit(status string, five, seven float64, resets int64) string` building the shape of `internal/agent/stream/testdata/rate_limit_allowed.jsonl`.
  - `TestAppendRateLimitAllowed`: append seq 1 allowed (0.08 / 0.5). Inserted count 0, `AgentEvents` empty, `LatestAgentRateLimit` gives `FiveHour.Utilization == 0.08`, `SevenDay.Utilization == 0.5`, `ResetsAt == time.Unix(resets,0).UTC()`, `ReceivedAt != nil`.
  - `TestAppendRateLimitRejectedIsAlsoStored`: rejected event is inserted (count 1, type `rate_limit_event`) and updates the value.
  - `TestAppendRateLimitWithoutWindowsKeepsValue`: allowed 0.08, then seq 2 `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected"}}` → value still 0.08, the rejected one is inserted.
  - `TestAppendRateLimitResendKeepsReceivedAt`: append seq 1, read `ReceivedAt`, sleep 2 ms, append seq 1 again → `ReceivedAt` unchanged. Append seq 1 with different utilization → value unchanged.
  - `TestLatestAgentRateLimitAcrossSessions`: two tasks, two sessions; session A gets 0.1, then session B gets 0.3 → 0.3. Then session A gets seq 2 with 0.4 → 0.4. Empty store → all three fields nil.
  - Extend `TestAgentHostInfo`: after appending an allowed rate limit at seq 3 (not inserted), `info.LastSeq == 3`.

- [x] **Step 2: Run them to see them fail**
  Run: `go test ./internal/store -run 'RateLimit|AgentHostInfo' -race`
  Expected: compile failure (`LatestAgentRateLimit` undefined).

- [x] **Step 3: Implement**
  - Migration with Up adding the three columns and Down dropping them (pattern of `00009_pull_request_status.sql`).
  - In `AppendAgentEvents`, before the insert, for `ev.Type == "rate_limit_event"`: decode `rate_limit_info`; if `ev.Seq > rate_limit_seq` (read once per transaction from the session row and kept in a local) and `unifiedWindows` is an object, `UPDATE agent_sessions SET rate_limit = <info JSON>, rate_limit_at = now, rate_limit_seq = ev.Seq`. If `status == "allowed"`, `continue` without inserting. Everything else falls through to today's insert.
  - `AgentHostInfo`: `LastSeq` = `MAX(COALESCE(MAX(agent_events.seq),0), rate_limit_seq)`.
  - `LatestAgentRateLimit`: `SELECT rate_limit, rate_limit_at FROM agent_sessions WHERE rate_limit <> '' ORDER BY rate_limit_at DESC, id DESC LIMIT 1`; map `unifiedWindows.five_hour` / `seven_day` (`resetsAt` unix seconds → UTC time). Missing window → nil.

- [x] **Step 4: Run the tests to see them pass**
  Run: `go test ./internal/store -race`
  Expected: PASS (including the existing migration tests).

- [x] **Step 5: Commit**
  `feat(store): keep the newest plan usage on the agent session`

### Task 2: Host sends allowed rate limit events, endpoint serves the newest

**Files:**
- Modify: `internal/agent/stream/stream.go` (`Keep`), `internal/agent/stream/stream_test.go` (`TestKeep`)
- Modify: `internal/server/api_agent.go` (register next to `list-agent-attention`)
- Test: `internal/server/api_agent_test.go`
- Regenerate: `web/openapi.json`, `web/src/api/schema.d.ts` (`make openapi`)

**Interfaces:**
- Consumes: `store.LatestAgentRateLimit` (Task 1).
- Produces: `GET /api/v1/agent-sessions/rate-limit` returning `model.AgentRateLimit`; TS type `Schemas["AgentRateLimit"]`.

- [x] **Step 1: Write the failing tests**
  - `TestKeep`: move `rate_limit_allowed` from `dropped` to `kept`; the doc comment of `Keep` loses the rate limit sentence.
  - `TestAgentRateLimitEndpoint` (pattern of `TestAgentAttentionList`): empty → 200 with `received_at`, `five_hour`, `seven_day` all null. After appending an allowed event through the host events endpoint the tests already use → `five_hour.utilization == 0.08`, `seven_day.utilization == 0.5`, `five_hour.resets_at` is RFC 3339.
- [x] **Step 2: Run them to see them fail**
  Run: `go test ./internal/agent/stream ./internal/server -run 'Keep|RateLimit' -race`
  Expected: FAIL (`Keep(rate_limit_allowed) = false`, 404 on the endpoint).
- [x] **Step 3: Implement** `Keep` without the `rate_limit_event` branch (drop the now unused JSON decode), and the Huma operation returning `&struct{ Body model.AgentRateLimit }`. Register it before the `{id}` routes so the path is not taken as a session ID (as `/attention` is).
- [x] **Step 4: Run** `go test ./internal/agent/... ./internal/server -race` then `make openapi`. Expected: PASS; `schema.d.ts` gains `AgentRateLimit` and `RateLimitWindow`.
- [x] **Step 5: Commit**
  `feat(agent): send plan usage to the server and serve the newest value`

### Task 3: Context and plan usage helpers (web, pure)

**Files:**
- Create: `web/src/features/agent/usage.ts`, `web/src/features/agent/usage.test.ts`
- Modify: `web/src/api/types.ts` (export `AgentRateLimit = Schemas["AgentRateLimit"]`, `RateLimitWindow = Schemas["RateLimitWindow"]`)

**Interfaces:**
- Consumes: `AgentEvent` (payload is the parsed JSON line), `AgentRateLimit` (Task 2).
- Produces:
  ```ts
  export type Level = "ok" | "warn" | "danger";
  export type ContextUsage = { tokens: number | null; window: number | null; percent: number | null };
  export function contextUsage(events: AgentEvent[]): ContextUsage;
  export function contextLevel(percent: number): Level;   // 70 / 80
  export function planLevel(percent: number): Level;      // 80 / 90
  export type PlanMeter = { percent: number | null; detail: string };
  export function planMeter(window: RateLimitWindow | null | undefined, receivedAt: string | null | undefined, now: Date): PlanMeter;
  ```
  `percent` is rounded to an integer. `planMeter` returns `percent: null` when there is no window (`No usage reported yet`) or `resets_at <= now` (`Reset at HH:MM, no newer value yet`); otherwise detail `Resets <time>` plus a second line `Updated <n> min ago` (`just now` under a minute). `<time>` is `HH:MM` when the reset is today in local time, else `<weekday short> H:MM`.

- [x] **Step 1: Write the failing tests** in `usage.test.ts` using events built like `timeline.fixtures.ts`:
  - top-level assistant usage `{input_tokens: 2, cache_creation_input_tokens: 209, cache_read_input_tokens: 39224}` with `message.model: "claude-haiku-5-5"` and a result with `modelUsage: {"claude-haiku-5-5": {contextWindow: 1000000}}` → `{tokens: 39435, window: 1000000, percent: 4}`.
  - a later assistant with `parent_tool_use_id: "toolu_1"` and huge usage is ignored.
  - no assistant → all null; assistant but no result → tokens set, window and percent null.
  - newest result without `modelUsage` → the earlier one's window is used; model key mismatch → largest `contextWindow`.
  - `contextLevel(69) == "ok"`, `(70) == "warn"`, `(80) == "danger"`; `planLevel(79) == "ok"`, `(80) == "warn"`, `(90) == "danger"`.
  - `planMeter` with `now` fixed: utilization 0.92 → 92 and `Resets 14:00`; past `resets_at` → null and `Reset at …`; null window → null and `No usage reported yet`; `Updated 12 min ago` from `receivedAt` 12 minutes before `now`.
- [x] **Step 2: Run** `pnpm --dir web test -- usage` → FAIL (module not found).
- [x] **Step 3: Implement** `usage.ts` with the signatures above.
- [x] **Step 4: Run** `pnpm --dir web test -- usage` → PASS.
- [x] **Step 5: Commit**
  `feat(web): compute context and plan usage for the agent tab`

### Task 4: Meters in an always-shown activity bar

**Files:**
- Modify: `web/src/api/queries.ts` (`queryKeys.agentRateLimit`, `useAgentRateLimit()`)
- Create: `web/src/features/agent/UsageMeters.tsx`, `web/src/features/agent/UsageMeters.module.css`, `web/src/features/agent/UsageMeters.test.tsx`
- Modify: `web/src/features/agent/ActivityBar.tsx` (+ `.module.css`), `web/src/features/agent/AgentTab.tsx`
- Test: `web/src/features/agent/AgentTab.test.tsx` (existing msw setup)

**Interfaces:**
- Consumes: Task 3 helpers, endpoint of Task 2.
- Produces:
  ```ts
  export function useAgentRateLimit(): UseQueryResult<AgentRateLimit>; // refetchInterval 60_000
  export function UsageMeters({ events }: { events: AgentEvent[] }): JSX.Element;
  export function ActivityBar({ session, question, events }: { session: AgentSession; question: boolean; events: AgentEvent[] }): JSX.Element;
  ```

- [x] **Step 1: Write the failing tests**
  - `UsageMeters.test.tsx` (msw handler for `*/api/v1/agent-sessions/rate-limit`): renders `Ctx 4%`, `5h 92%`, `7d 41%`; the 5h meter has `data-level="danger"`; each meter is a button whose accessible name includes the detail (`aria-label`) and clicking it opens a popover with `Resets 14:00`. With `vi.useFakeTimers()` and `resets_at` one minute ahead, advancing 61 s shows `5h —` without a refetch.
  - `AgentTab.test.tsx`: for a session in `idle` and in `finished`, the `Agent activity` status region is present and contains `Ctx`; in `idle` there is no `Working…` and no Interrupt.
- [x] **Step 2: Run** `pnpm --dir web test -- UsageMeters AgentTab` → FAIL.
- [x] **Step 3: Implement**
  - `useAgentRateLimit`: GET the endpoint, `refetchInterval: 60_000`. `useRefetchOnTurnEnd` in `AgentTab.tsx` also invalidates `queryKeys.agentRateLimit`.
  - `UsageMeters`: three meters, each a Radix `Popover.Trigger` (keyboard and tap) with `title` for hover, a number and a small bar whose width is the percent and whose color follows `data-level`. A `useNow()` minute ticker (`setInterval` 60 s) feeds `planMeter`.
  - `ActivityBar`: never returns null; left side as today when `barText` is not null, otherwise empty; `UsageMeters` on the right (`margin-left: auto`). Wrap on narrow widths. Pass `events` from `Conversation` in `AgentTab.tsx`.
- [x] **Step 4: Run** `pnpm --dir web test` and `pnpm --dir web lint` → PASS. Then `make ci` → PASS.
- [x] **Step 5: Commit**
  `feat(web): show context and plan usage in the agent activity bar`

### Task 5: Try it and record it

**Files:**
- Modify: `AGENTS.md` (Status: one paragraph naming the spec and this plan, like the other features)

- [x] **Step 1:** `make web-e2e` → PASS (the bar now shows in idle; fix any e2e that assumed it hidden, without weakening what it checks).
- [x] **Step 2:** `make preview TASK=<task ID>` (outside the sandbox), start an agent session on a throwaway task in the preview and check that `Ctx` gets a value after the first turn and `5h`/`7d` show values with tooltips. Paste the preview URL for the owner.
- [x] **Step 3:** Update `AGENTS.md`, run `make ci` → PASS.
- [x] **Step 4: Commit**
  `docs: record the agent usage meters`
