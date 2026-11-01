# Agent conversation tail load Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Open the Agent tab on the newest 200 events, follow the live stream at once, and load older events on scroll or when the view needs them, with compressed API responses.

**Architecture:** The events list endpoint gains `before` and `latest`, backed by one new store query. `useAgentStream` fetches the newest page, opens the stream from its newest seq, and exposes `loadOlder`. The timeline asks for older pages near its top and keeps the reading position when they are prepended. `Conversation` asks for older pages in the background while a pending card or the context meter's inputs may be further back. chi's `middleware.Compress` wraps the API router.

**Tech Stack:** Go 1.26, chi v5.5.0, Huma v2, SQLite; React 19, TypeScript, Vitest + MSW, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-agent-tail-load-design.md` (refines section 4.8 of `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md`).

## Global Constraints

- Page size 200 events, for the first page and every older page (spec 3.2).
- Older pages load when `scrollTop <= 300` px (spec 3.3). The follow rule stays at 40px.
- UI copy, exact: "Loading conversation…" and "Loading earlier…" (with the ellipsis character `…`).
- `limit` keeps its default 500 and cap 5000 on the API.
- Existing `after`-only paging (host upload checks, SSE catch-up) must behave exactly as today.
- The SSE stream (`text/event-stream`) is not compressed and still flushes each frame; `/mcp` is not wrapped.
- No fuda task IDs in code, comments, commits or docs. Commits: English, Conventional Commits, files end with a newline.
- `make ci` must pass at the end of every task; `make openapi` regenerates `web/openapi.json` and `web/src/api/schema.d.ts`.

## Review Focus

1. A session in `requires_action` whose pending card is more than 200 events back: the card must appear without the owner scrolling (Task 5 test `loadsOlderUntilPendingCardFound`).
2. Events arriving on the stream while an older page is in flight: no duplicates, order by seq (Task 3 test `olderPageAndStreamMerge`).
3. A first page that renders almost nothing (tool results whose calls are further back): the view keeps loading until it fills or reaches the start (Task 4 test `requestsOlderWhileNearTop`, Task 6 e2e).
4. Switching to another session while an older page is in flight: the old page must not land in the new session (Task 3 test `olderPageOfPreviousSessionIsDropped`).
5. A conversation shorter than one page: no "Loading earlier…" line and no older request (Task 3 test `shortFirstPageHasNoOlder`).

---

### Task 1: API `before` and `latest` on the events list

**Files:**
- Modify: `internal/model/agent.go`: add `AgentEventRange`
- Modify: `internal/store/agent.go:516` (`AgentEvents`)
- Modify: `internal/agent/manager.go:416` (`Events`)
- Modify: `internal/server/api_agent.go:72-76,368-385`
- Regenerate: `web/openapi.json`, `web/src/api/schema.d.ts`
- Test: `internal/store/agent_test.go`, `internal/server/api_agent_test.go`

**Interfaces:**
- Produces: `model.AgentEventRange{After, Before int64; Limit int; Latest bool}`; `func (s *Store) AgentEventsRange(ctx context.Context, sessionID string, r model.AgentEventRange) ([]model.AgentEvent, error)`; `func (m *Manager) EventsRange(ctx context.Context, sessionID string, r model.AgentEventRange) ([]model.AgentEvent, error)` (checks the session exists like `Events`); query parameters `before` (int64, minimum 0, default 0 = no bound) and `latest` (bool, default false) on `list-agent-events`.
- `Store.AgentEvents(ctx, sid, after, limit)` stays and delegates to `AgentEventsRange` with `{After: after, Limit: limit}`. `Manager.Events` stays for the SSE handler.

- [ ] **Step 1: Write the failing store test `TestAgentEventsRange`** in `internal/store/agent_test.go`, using the helpers of `TestAppendAgentEventsDedupes` (`newSession`, `claudeEvent`, `mustAppend`). Append seqs 1..10, then assert the seqs returned:
  - `{Limit: 3, Latest: true}` → `[8 9 10]`
  - `{Before: 8, Limit: 3, Latest: true}` → `[5 6 7]`
  - `{Before: 3, Limit: 3, Latest: true}` → `[1 2]`
  - `{After: 4, Before: 8, Limit: 10, Latest: true}` → `[5 6 7]`
  - `{After: 2, Before: 6, Limit: 2}` → `[3 4]`
  - `{After: 7}` (limit 0 = no limit) → `[8 9 10]`
- [ ] **Step 2: Run** `go test ./internal/store -run TestAgentEventsRange` → FAIL (undefined `AgentEventsRange`).
- [ ] **Step 3: Implement `AgentEventsRange`.** One query: `WHERE session_id = ? AND seq > ? AND (? = 0 OR seq < ?)`, `ORDER BY seq DESC` when `Latest`, else `ASC`, `LIMIT ?` (-1 when `Limit <= 0`); reverse the slice in Go when `Latest`. Make `AgentEvents` delegate.
- [ ] **Step 4: Run** `go test ./internal/store` → PASS.
- [ ] **Step 5: Write the failing API test `TestAgentEventsListLatest`** in `internal/server/api_agent_test.go`, after the style of `TestAgentEventsList`: append seqs 1..5; `GET .../events?latest=true&limit=2` returns seqs `[4,5]`; `?latest=true&before=4&limit=2` returns `[2,3]`; `?after=1&limit=10` still returns `[2,3,4,5]`.
- [ ] **Step 6: Run** `go test ./internal/server -run TestAgentEventsList` → FAIL (unknown query parameters are ignored, so `latest` returns `[1,2]`).
- [ ] **Step 7: Add `Before int64` (`query:"before" minimum:"0" doc:"Only events with a smaller seq (0: no bound)"`) and `Latest bool` (`query:"latest" doc:"Return the newest events of the range instead of the oldest, still in ascending seq order"`) to `agentListEventsInput`; the handler calls `s.agent.EventsRange`. Add `Manager.EventsRange`.**
- [ ] **Step 8: Run** `go test ./internal/... && make openapi` → PASS, and `git diff --stat` shows `web/openapi.json` and `web/src/api/schema.d.ts` changed.
- [ ] **Step 9: Run** `make ci` → PASS.
- [ ] **Step 10: Commit** `feat(server): list the newest agent events before a seq`.

### Task 2: Compress API responses

**Files:**
- Modify: `internal/server/server.go:109-112` (`New`)
- Test: `internal/server/compress_test.go` (create)

**Interfaces:**
- Produces: nothing new for later tasks.

- [ ] **Step 1: Write the failing tests** in `internal/server/compress_test.go`, using the agent API harness (`newAgentAPI`, `liveSession`, `agentToken`) from `api_agent_test.go`. Use a client transport with `DisableCompression: true` so the test sees raw encodings.
  - `TestJSONResponsesAreGzipped`: `GET /api/v1/agent-sessions/{id}/events` with `Accept-Encoding: gzip` → `Content-Encoding: gzip`, and the gunzipped body parses as JSON with an `events` key.
  - `TestStreamIsNotCompressed`: `GET .../stream?after=0` with `Accept-Encoding: gzip` → no `Content-Encoding` header, `Content-Type: text/event-stream`, and the first `session` frame arrives before the request context's 5-second deadline (proves per-frame flushing, as in `TestStreamSendsNewEvents`).
- [ ] **Step 2: Run** `go test ./internal/server -run 'Gzipped|NotCompressed'` → `TestJSONResponsesAreGzipped` FAILS.
- [ ] **Step 3: In `New`, call `r.Use(middleware.Compress(5))` before `registerAPI(r, st, opts)`** (chi requires middlewares before routes). Comment why: event lists are megabytes of JSON on the phone, and the default type list leaves `text/event-stream` alone.
- [ ] **Step 4: Run** `go test ./internal/server` → PASS (all existing tests too; the in-process MCP client sends no `Accept-Encoding`).
- [ ] **Step 5: Run** `make ci` → PASS.
- [ ] **Step 6: Commit** `perf(server): gzip API responses`.

### Task 3: `useAgentStream` loads the tail first

**Files:**
- Modify: `web/src/features/agent/useAgentStream.ts`
- Test: `web/src/features/agent/useAgentStream.test.tsx`

**Interfaces:**
- Consumes: `latest` and `before` query parameters from Task 1 (typed by the regenerated schema).
- Produces: `useAgentStream(sessionId: string): { events: AgentEvent[]; session: AgentSession | undefined; connected: boolean; loaded: boolean; hasOlder: boolean; loadingOlder: boolean; loadOlder(): void }`.
  - `loaded`: the first page has arrived.
  - `hasOlder`: false once a page came back with fewer than 200 events. Before `loaded`, it is false.
  - `loadingOlder`: an older page is in flight.
  - `loadOlder()`: fetches `latest=true&before=<oldest seq loaded>&limit=200`, merged with `mergeEvents`. It does nothing while loading, before `loaded` or when `!hasOlder`. A failure leaves `hasOlder` true so the next call retries.

- [ ] **Step 1: Update and add the failing tests** (MSW handlers read `latest`, `before` and `limit` from the request URL):
  - Change `streamMergesWithoutDuplicates` and the other existing tests so that the events handler serves the first request (`latest=true`, no `before`). Their assertions stay the same.
  - `firstPageIsTheNewest`: the first events request has `latest=true` and `limit=200` and no `before`. The stream's `after` is the newest seq of that page.
  - `loadOlderFetchesBeforeOldest`: the first page is seqs 201..400 (200 events). Then `hasOlder` is true. `loadOlder()` requests `before=201`, and the events become 1..400 in order. That page has 200 events, so `hasOlder` stays true. A third page of 50 events sets `hasOlder` false.
  - `shortFirstPageHasNoOlder`: the first page has 3 events. Then `loaded` is true and `hasOlder` is false, and `loadOlder()` makes no request.
  - `olderPageAndStreamMerge`: the stream sends seq 401 while the older page (1..200) is in flight. The final seqs are `1..401`, ascending, with no duplicates.
  - `olderPageOfPreviousSessionIsDropped`: call `loadOlder()`, rerender with session `s2` before the page resolves, then resolve it. `s2`'s events contain none of the `s1` page.
- [ ] **Step 2: Run** `pnpm --dir web test -- useAgentStream` → the new tests FAIL.
- [ ] **Step 3: Implement.** In `run`, replace `loadStored()` with a single newest-page fetch on first entry, which sets `loaded` and `hasOlder` (`page.length === 200`). Reconnects reuse `lastSeq` as today. `loadOlder` lives outside the effect. It reads the oldest seq from the current events (keep a ref in sync), and it takes the effect's current `AbortSignal` from a ref so a session switch aborts it. A ref guard keeps two calls from running at once. Reset `loaded`, `hasOlder` and `loadingOlder` in the render-time reset next to `events`.
- [ ] **Step 4: Run** `pnpm --dir web test -- useAgentStream` → PASS.
- [ ] **Step 5: Run** `make ci` → PASS.
- [ ] **Step 6: Commit** `perf(web): load the newest agent events first`.

### Task 4: Timeline loads older on scroll and keeps the view

**Files:**
- Modify: `web/src/features/agent/ConversationTimeline.tsx` (`Timeline`)
- Modify: `web/src/features/agent/ConversationTimeline.module.css` (styles for the two loading lines, muted like `.system`)
- Test: `web/src/features/agent/ConversationTimeline.test.tsx`

**Interfaces:**
- Produces: `Timeline` props become `{ items: TimelineItem[]; sessionState: string; sessionId: string; loaded: boolean; hasOlder: boolean; loadingOlder: boolean; onNeedOlder(): void }`.

- [ ] **Step 1: Write the failing tests.** jsdom does no layout, so set `scrollHeight`, `clientHeight` and `scrollTop` on the `data-testid="timeline"` element with `Object.defineProperty`.
  - `showsLoadingBeforeFirstPage`: `loaded=false` renders "Loading conversation…" and no items.
  - `showsLoadingEarlier`: `loadingOlder=true` renders "Loading earlier…" above the first item.
  - `requestsOlderWhileNearTop`: `hasOlder=true`. A scroll event with `scrollTop=250` calls `onNeedOlder` once. A scroll with `scrollTop=301` does not call it. With `loadingOlder=true` a scroll at `scrollTop=0` does not call it either.
  - `requestsOlderWhenViewNotFilled`: `loaded=true`, `hasOlder=true`, `scrollHeight=clientHeight=500`, `scrollTop=0`. The first render calls `onNeedOlder` without any scroll event.
  - `keepsPositionWhenPrepending`: The owner is scrolled up (`scrollHeight=2000`, `clientHeight=500`, `scrollTop=800`, then a scroll event). Rerender with two items prepended and `scrollHeight=2600`. Then `scrollTop` is `1400`.
  - `followsBottomOnAppend`: the existing follow behavior still sets `scrollTop` to `scrollHeight` while within 40px of the bottom.
- [ ] **Step 2: Run** `pnpm --dir web test -- ConversationTimeline` → the new tests FAIL.
- [ ] **Step 3: Implement.**
  - Keep a ref with the distance from the bottom (`scrollHeight - scrollTop`). Update it in `onScroll` and at the end of the layout effect.
  - In the layout effect on `items`:
    - If following, go to the bottom as today.
    - Else, if the first item's key changed, set `scrollTop = scrollHeight - distance`.
  - After that, in both `onScroll` and the layout effect, call `onNeedOlder()` if `loaded && hasOlder && !loadingOlder && scrollTop <= 300`. A view that is not filled has `scrollTop` 0, so it is covered.
  - Constants: `olderThresholdPx = 300`. Comment why: start before the owner reaches the top, so the page is usually there in time.
- [ ] **Step 4: Run** `pnpm --dir web test -- ConversationTimeline` → PASS.
- [ ] **Step 5: Run** `make ci` → PASS (the `Timeline` caller in `AgentTab.tsx` passes the new props from `useAgentStream`; wire `onNeedOlder={loadOlder}` here so the build stays green).
- [ ] **Step 6: Commit** `feat(web): load earlier agent events on scroll`.

### Task 5: Background loading for the pending card and the context meter

**Files:**
- Modify: `web/src/features/agent/AgentTab.tsx` (`Conversation`)
- Test: `web/src/features/agent/AgentTab.test.tsx`

**Interfaces:**
- Consumes: `useAgentStream` (Task 3), `contextUsage` from `web/src/features/agent/usage.ts`, `TimelineItem`.
- Produces: `function needsOlder(items: TimelineItem[], events: AgentEvent[], state: string): boolean`, exported from `AgentTab.tsx` for the test (or from a small new `web/src/features/agent/needsOlder.ts` if lint objects to non-component exports).
  - It returns true when `state === "requires_action"` and no pending card is among `items`. Cards of subagents sit under their tool calls, so walk the children as `questionPending` does.
  - It also returns true when `contextUsage(events)` gives `tokens === null` or `window === null`.

- [ ] **Step 1: Write the failing tests.**
  - `needsOlder` unit cases: `requires_action` without a pending card → true; `requires_action` with a pending card → false; `idle` with a meter whose tokens and window are both known → false; `idle` without any top-level assistant usage → true.
  - `loadsOlderUntilPendingCardFound` (MSW, rendered `AgentTab`):
    - The session is `requires_action`. The first page (200 events, seqs 301..500) holds only subagent assistant text. The older page (seqs 101..300) holds the `control_request/can_use_tool` for `Bash`.
    - Without any scroll, the "Allow" button appears.
    - The second events request had `before=301`.
- [ ] **Step 2: Run** `pnpm --dir web test -- AgentTab` → FAIL.
- [ ] **Step 3: Implement.** In `Conversation`, add an effect: when `loaded && hasOlder && !loadingOlder && needsOlder(items, events, state)`, call `loadOlder()`. Comment the why, referring to spec 3.2a in words (cards and meter inputs may lie beyond the first page).
- [ ] **Step 4: Run** `pnpm --dir web test -- AgentTab` → PASS.
- [ ] **Step 5: Run** `make ci` → PASS.
- [ ] **Step 6: Commit** `feat(web): load earlier agent events for pending cards and usage`.

### Task 6: End-to-end flow and docs

**Files:**
- Modify: `internal/agent/stubclaude/stub.go` (`turn`), `internal/agent/stubclaude/stub_test.go`
- Modify: `web/e2e/agent.spec.ts`
- Modify: `docs/superpowers/specs/2026-11-01-fuda-agent-tail-load-design.md` (Status line), `docs/superpowers/specs/2026-10-31-fuda-agent-sessions-design.md` (4.8 "Conversation" and "Live updates" bullets: one sentence each pointing to the new spec), `AGENTS.md` (Status paragraph: one sentence naming the spec and plan, like the other entries)

**Interfaces:**
- Produces: the stub scenario `STUB-LONG`. It emits 450 assistant text events "Filler 1" … "Filler 450", then asks permission for `Write` like `STUB-APPROVE`.

- [ ] **Step 1: Write the failing stub test** `TestStubLongEmitsFillerThenAsks` in `stub_test.go`, after the existing scenario tests. The output holds 450 assistant events whose text is "Filler N" in order, then one `control_request` with `tool_name` "Write".
- [ ] **Step 2: Run** `go test ./internal/agent/stubclaude` → FAIL; implement the `STUB-LONG` case reusing `s.text` and the `STUB-APPROVE` branch; run again → PASS.
- [ ] **Step 3: Write the e2e test** `agent: a long conversation opens at its end` in `web/e2e/agent.spec.ts`:
  1. Start an agent with "STUB-LONG" and wait for "Needs you".
  2. Reload the page.
  3. "Allow" and "Filler 450" become visible, and `getByText("Filler 1", { exact: true })` has count 0.
  4. Scroll the timeline to the top repeatedly (`el.scrollTop = 0` via `evaluate`, inside `expect.poll` or `toPass`) until "Filler 1" (exact) is attached.
  5. Click "Allow", then finish the session as the other flows do.
- [ ] **Step 4: Run** `make web-e2e` → PASS.
- [ ] **Step 5: Update the docs** listed above. Set the spec Status to `implemented`.
- [ ] **Step 6: Run** `make ci` → PASS.
- [ ] **Step 7: Commit** `test(e2e): open a long agent conversation at its end` (docs in the same commit, or a separate `docs:` commit).
