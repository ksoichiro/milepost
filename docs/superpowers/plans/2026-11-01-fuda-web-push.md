# Web Push Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Send a Web Push notification when an agent session's badge becomes Needs you, Your turn or Failed, so it arrives with every fuda tab closed.

**Architecture:** The store detects badge transitions inside the writing transaction and hands a small event to a notifier callback after commit. A `push` package queues events, builds the payload (quiet hours decide `silent` per subscription) and posts to every stored subscription with `webpush-go`. A hand-written worker script (loaded with Workbox `importScripts`) shows the notification and handles clicks. The Preferences switch subscribes and unsubscribes this browser. The polling tab notification is removed.

**Tech Stack:** Go 1.26, SQLite (goose migration), chi + Huma v2, `github.com/SherClockHolmes/webpush-go`, React 19 + TypeScript, vite-plugin-pwa (Workbox), vitest.

Commit steps are unticked on purpose: commits wait for the owner.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-web-push-design.md`. The earlier `docs/superpowers/specs/2026-10-31-fuda-agent-notifications-design.md` still defines the badges that notify, the labels (3.2) and the tag (3.3).

## Global Constraints

- Pure Go, no cgo. Comments explain why, in English. Files end with a newline.
- Tag: `agent-<session ID>-<badge>`. Title: `<label>: <display ID>`. Body: the task title. Labels: Question, Approval needed, Your turn, Failed.
- Badges that push: `needs_you`, `your_turn`, `failed`, and only when the session or badge changed. `working` never pushes. Idle to stopped is the same badge, so no repeat.
- The VAPID key pair lives in the `settings` table (`vapid_private_key`, `vapid_public_key`) and is never regenerated. The private key must not appear in `GET /api/v1/settings`, the OpenAPI schema, logs or exports.
- Quiet hours: `HH:MM` start and end plus an IANA zone, stored per subscription, end exclusive, start later than end wraps midnight, start equal to end is no window. Inside the window the payload has `silent: true`; the push is still sent and shown.
- The service worker always shows a notification for a push.
- Push endpoints are secrets: log only the host.
- Only `fuda server run` opens the database; handlers only map requests and errors (`ErrInvalid` is 422).
- Tracker IDs are never written into files, commit messages or branch names. Commit steps below apply only when the operator has delegated commits.
- Commands that need the network (`go get`) or write outside the sandbox run unsandboxed in Claude Code.

## Review Focus

1. One dead or slow endpoint must not delay or break the others (Task 3 tests).
2. A quiet window that wraps midnight, in a zone other than the server's (Task 3).
3. The private VAPID key leaking through settings, the OpenAPI schema or an export (Task 4).
4. The page loading with permission revoked, the server row gone, or a different public key: it must repair or show off without prompting or throwing (Task 6).
5. fuda served under a base path: the click URL must stay under the worker's scope (Task 5).

---

### Task 1: Subscriptions and VAPID keys in the store

**Files:**
- Create: `internal/store/migrations/00012_push.sql` (use the highest existing number plus one when you implement; other branches add migrations too)
- Create: `internal/model/push.go`, `internal/store/push.go`, `internal/store/push_test.go`

**Interfaces:**
- Produces (`internal/model/push.go`):
  `type PushSubscription struct { Endpoint, P256dh, Auth, QuietStart, QuietEnd, QuietTZ string; CreatedAt, UpdatedAt time.Time }`
- Produces (`internal/store/push.go`):
  - `func (s *Store) PutPushSubscription(ctx context.Context, sub model.PushSubscription) error` upserts by endpoint, replacing keys and quiet fields. Wraps `ErrInvalid` when: endpoint is not an absolute http or https URL, `P256dh` or `Auth` is empty, quiet fields are not all empty or all set, a time is not `HH:MM` 00:00 to 23:59, or `time.LoadLocation(QuietTZ)` fails.
  - `func (s *Store) DeletePushSubscription(ctx context.Context, endpoint string) error` (no error when missing)
  - `func (s *Store) ListPushSubscriptions(ctx context.Context) ([]model.PushSubscription, error)`
  - `func (s *Store) EnsurePushKeys(ctx context.Context, gen func() (priv, pub string, err error)) (priv, pub string, err error)` returns the stored pair, or calls `gen` once, stores it with actor `system` and returns it.

- [x] **Step 1: Write failing tests in `push_test.go`** (use the helpers of `testutil_test.go`): `TestPutPushSubscriptionRoundTrip`, `TestPutPushSubscriptionReplaces` (second Put with other keys and an empty quiet window replaces all), `TestPutPushSubscriptionInvalid` (table: bad endpoint, empty auth, start without end, `24:00`, `9:5`, zone `Mars/Base`; each `errors.Is(err, ErrInvalid)`), `TestDeletePushSubscriptionMissing`, `TestEnsurePushKeysOnce` (two calls, `gen` runs once, same pair, rows in `settings`).
- [x] **Step 2: Run** `go test ./internal/store -run 'Push' -v`. Expected: compile failure.
- [x] **Step 3: Add the migration** creating `push_subscriptions(endpoint TEXT PRIMARY KEY, p256dh TEXT NOT NULL, auth TEXT NOT NULL, quiet_start TEXT NOT NULL DEFAULT '', quiet_end TEXT NOT NULL DEFAULT '', quiet_tz TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL)` with a Down that drops it.
- [x] **Step 4: Implement the model and the four store methods.** Follow `setStringTx`/`nowString` in `settings.go` for the key rows and `withTx`/`readTx` for transactions.
- [x] **Step 5: Run** `go test ./internal/store -v`. Expected: PASS (including the migration tests).
- [ ] **Step 6: Commit** `feat(store): push subscriptions and VAPID key storage`.

### Task 2: Badge transitions reach a notifier

**Files:**
- Modify: `internal/store/store.go` (field and setter), `internal/store/agent.go` (`AgentAttention` query, `AppendAgentEvents`, `UpdateAgentSession`)
- Create: `internal/store/agent_push_test.go`

**Interfaces:**
- Produces: `func (s *Store) SetAgentNotifier(fn func(model.AgentAttention))`. `fn` runs after the commit, outside `writeMu`, once per transition; it must not block.
- Internal: `queryAttention(tx *sql.Tx, where string, args ...any) ([]model.AgentAttention, error)` (the body of today's `AgentAttention`, with `where` appended to its `WHERE`); `attentionOf(tx *sql.Tx, taskID string) (*model.AgentAttention, error)` (nil when the task has no session that is not finished); `pushDue(before, after *model.AgentAttention) bool`.

- [x] **Step 1: Write failing tests in `agent_push_test.go`** with a recording notifier: `TestNotifierWorkingToNeedsYou` (a can_use_tool event with `{"request":{"tool_name":"AskUserQuestion"}}` gives one item with `Badge "needs_you"`, `Question true`, the right `DisplayID` and `Title`), `TestNotifierRunningToFailedByUpdate` (`UpdateAgentSession` with `State: failed`), `TestNotifierIdleToStoppedIsQuiet`, `TestNotifierRepeatedBadgeIsQuiet`, `TestNotifierFinishIsQuiet`, `TestNotifierNewSessionAfterFinishedIsQuiet` (create is working), `TestNotifierNotCalledOnFailedTransaction` (unknown session ID, `ErrNotFound`), `TestNotifierRunsAfterCommit` (the callback reads the session through the store and sees the new state; no deadlock).
- [x] **Step 2: Run** `go test ./internal/store -run Notifier -v`. Expected: compile failure.
- [x] **Step 3: Extract `queryAttention`** from `AgentAttention` without changing its result, then add `attentionOf` using `AND a.task_id = ?`. Run the existing `AgentAttention` tests: still PASS.
- [x] **Step 4: Hook the two writers.** In both, load `a` with `agentSessionByID`, compute `before := attentionOf`, do the existing work, compute `after`, and if `pushDue(before, after)` remember `*after`. After `withTx` returns nil call the notifier. `pushDue`: `after` non-nil, its badge is one of the three, and `before` is nil or differs in `SessionID` or `Badge`. `UpdateAgentSession` gains a read of the session inside its transaction; keep its not-found error text.
- [x] **Step 5: Run** `go test ./internal/store -v -race`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(store): notify on agent badge transitions`.

### Task 3: The `push` package

**Files:**
- Modify: `go.mod`, `go.sum` (`go get github.com/SherClockHolmes/webpush-go`)
- Create: `internal/push/quiet.go`, `payload.go`, `notifier.go` and a `_test.go` for each

**Interfaces:**
- Consumes: Task 1 store methods, `model.AgentAttention`.
- Produces:
  - `func Silent(now time.Time, start, end, tz string) bool`
  - `type Payload struct { Title string "json:\"title\""; Body string "json:\"body\""; Tag string "json:\"tag\""; Silent bool "json:\"silent\""; DisplayID string "json:\"display_id\""; ProjectPrefix string "json:\"project_prefix\"" }`
  - `func NewPayload(a model.AgentAttention) (Payload, bool)` (false for `working`), with the labels of the Global Constraints.
  - `type Notifier struct{ ... }`, `func New(ctx context.Context, st *store.Store, subject string) (*Notifier, error)` (ensures keys with `webpush.GenerateVAPIDKeys`), `func (n *Notifier) PublicKey() string`, `func (n *Notifier) Enqueue(a model.AgentAttention)` (buffered queue of 64, drops and logs when full, never blocks), `func (n *Notifier) Run(ctx context.Context)`.
  - Test seam: unexported field `send func(ctx context.Context, sub model.PushSubscription, body []byte) (status int, err error)`; the default wraps `webpush.SendNotification` with TTL 86400, urgency high, a 10 second timeout.

- [x] **Step 1: Write failing tests.**
  - `quiet_test.go`: `TestSilent` table: no window, equal start and end, inside, start inclusive, end exclusive, wrapping midnight (22:00 to 07:00 at 23:30 and at 06:59 and at 07:00), a zone (the same instant is inside for `Asia/Tokyo` and outside for `UTC`).
  - `payload_test.go`: `TestNewPayload` for each label (Question, Approval needed, Your turn, Failed), tag, title format and `working` giving false.
  - `notifier_test.go`: `TestRunSendsToEverySubscriptionWithOwnSilent` (two subscriptions, one inside its quiet window), `TestRunDeletesGoneSubscriptions` (404 and 410 removed, 500 kept), `TestRunOneSlowEndpointDoesNotDelayOthers` (one send blocks until the test ends), `TestEnqueueNeverBlocks` (65 items with no `Run`), `TestNewKeepsKeysAcrossRestarts`.
- [x] **Step 2: Run** `go get github.com/SherClockHolmes/webpush-go` (network), then `go test ./internal/push -v`. Expected: compile failure.
- [x] **Step 3: Implement.** `Run` loops on the queue; per item it lists subscriptions, builds the payload once, then sends to each in its own goroutine and waits for all. Log failures with the endpoint host only.
- [x] **Step 4: Run** `go test ./internal/push -v -race`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(push): payload, quiet hours and sender`.

### Task 4: HTTP API and server wiring

**Files:**
- Create: `internal/server/api_push.go`, `internal/server/api_push_test.go`
- Modify: `internal/server/server.go` (`Options.PushPublicKey string`, register the routes), `internal/config/config.go` (`Push.Subject`, key `push.subject`, env `FUDA_PUSH_SUBJECT`, default `mailto:fuda@localhost`; follow how `Agent.Model` and `FUDA_AGENT_MODEL` are defined), `internal/cli/server.go` (create the notifier after `store.Open`, `st.SetAgentNotifier(n.Enqueue)`, `go n.Run(sigCtx)`, set `opts.PushPublicKey = n.PublicKey()`), `web/openapi.json` and `web/src/api/schema.d.ts` (generated)

**Interfaces:**
- `GET /api/v1/push/public-key` returns `{"public_key": string}`; 503 when `PushPublicKey` is empty.
- `PUT /api/v1/push/subscription` body `{endpoint, p256dh, auth, quiet_start, quiet_end, quiet_tz}` returns 204; store `ErrInvalid` maps to 422.
- `DELETE /api/v1/push/subscription?endpoint=<url>` returns 204 also when missing.

- [x] **Step 1: Write failing tests** in `api_push_test.go` (style of `api_settings_test.go`): `TestPushPublicKey`, `TestPushPublicKeyUnavailable`, `TestPutSubscriptionStoresAndReplaces`, `TestPutSubscriptionInvalid422`, `TestDeleteSubscriptionMissing204`, `TestPrivateKeyNeverExposed` (with the keys stored, neither `GET /api/v1/settings` nor `GET /openapi.json` contains `vapid_private_key`, `vapid_private` or the private key value).
- [x] **Step 2: Run** `go test ./internal/server -run Push -v`. Expected: FAIL.
- [x] **Step 3: Implement the handlers and wiring.** Check `internal/export` and `internal/server/api_data.go`: if any export includes `settings` rows, exclude the `vapid_` keys there and add a test; if none does, say so in the commit body.
- [x] **Step 4: Run** `make openapi`, then `go test ./... -race` and `make lint`. Expected: PASS, and `git diff --stat` shows only the two generated files plus the code.
- [ ] **Step 5: Commit** `feat(server): push subscription API and wiring`.

### Task 5: Service worker push handlers

**Files:**
- Create: `web/public/push-sw.js`, `web/src/sw/pushScript.test.ts`
- Modify: `web/vite.config.ts` (`workbox.importScripts: ["push-sw.js"]`)

**Interfaces:**
- The script listens on `self` for `push` and `notificationclick` and uses no imports. `push` data is the `Payload` JSON of Task 3.
- Consumes at runtime: the notification `data` it sets itself: `{ displayId, projectPrefix }`.
- Produces for the page: a message `{ type: "agent-push", displayId, tag }` to every window client after showing.

- [x] **Step 1: Write failing tests** in `pushScript.test.ts`: load the script source with `new Function("self", source)(fakeSelf)` and drive the registered listeners. `shows title, body, tag, silent and data`; `silent true is passed through`; `always shows something for unparsable data` (generic title `fuda`); `posts agent-push to window clients`; `click closes the notification and focuses an open window and navigates it`; `click opens a window when none is open`; `click URL stays under the scope` (scope `https://h.example/fuda/` gives `https://h.example/fuda/p/FUDA/tasks/FUDA-100?tab=agent`).
- [x] **Step 2: Run** `pnpm --dir web test -- pushScript`. Expected: FAIL (file missing).
- [x] **Step 3: Write `push-sw.js`.** Wrap `showNotification` and the client message in `event.waitUntil`. Build the URL with `new URL(path, self.registration.scope)`.
- [x] **Step 4: Add `importScripts` to `vite.config.ts`.** Run `make web`, then confirm `internal/webui/dist/sw.js` contains `importScripts("push-sw.js")` (or the quoted equivalent) and `dist/push-sw.js` exists, and the precache, `navigateFallback`, `skipWaiting` and `clientsClaim` settings are still in `sw.js`.
- [x] **Step 5: Run** `pnpm --dir web test` and `pnpm --dir web lint`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(web): service worker push and click handlers`.

### Task 6: Subscription client and Preferences

**Files:**
- Create: `web/src/lib/push.ts`, `web/src/lib/push.test.ts`
- Modify: `web/src/lib/preferences.ts` and its test (remove `agentNotifications`; add `pushQuietStart: string` and `pushQuietEnd: string`, default `""`; unknown stored values fall back to defaults as today), `web/src/features/preferences/PreferencesScreen.tsx` and its test

**Interfaces:**
- Produces (`push.ts`):
  - `type PushState = "unsupported" | "blocked" | "off" | "on"`
  - `type Quiet = { start: string; end: string }`
  - `getPushState(): Promise<PushState>`: `unsupported` without a secure context, `serviceWorker`, `PushManager` or a registration (`navigator.serviceWorker.getRegistration()` is undefined in dev); `blocked` when permission is `denied`; `on` with a subscription and permission `granted`; else `off`.
  - `enablePush(quiet: Quiet): Promise<PushState>`: asks permission, fetches the public key, `pushManager.subscribe({ userVisibleOnly: true, applicationServerKey })`, then PUTs the subscription with the zone from `Intl.DateTimeFormat().resolvedOptions().timeZone`.
  - `disablePush(): Promise<void>`: DELETE on the server first, then `unsubscribe()`.
  - `syncPush(quiet: Quiet): Promise<void>`: when `on`, resubscribes if the subscription's `applicationServerKey` differs from the server's public key, then PUTs; swallows network errors and never prompts.

- [x] **Step 1: Write failing tests** with a fake `navigator.serviceWorker` and the API mocking used by `ServerSection.test.tsx`: `push.test.ts`: states (`unsupported`, `blocked`, `off`, `on`), `enablePush` PUT body, `disablePush` order, `syncPush` re-PUTs, `syncPush` resubscribes on key mismatch, `syncPush` does nothing and does not throw when `blocked` or offline. `PreferencesScreen.test.tsx`: the switch reflects `getPushState`, turning on and off call `enablePush`/`disablePush`, the time fields show the stored values, changing a time stores it and calls `syncPush` when on, clearing one removes the window (both stored as `""`), and the disabled hint text for `unsupported` and `blocked`.
- [x] **Step 2: Run** `pnpm --dir web test -- push preferences Preferences`. Expected: FAIL.
- [x] **Step 3: Implement** `push.ts` and the Preferences section. In `notificationOptions`, `agentNotifications` is replaced by a dedicated row for push (keep the refine row unchanged); the label stays "Notify when an agent needs you"; add the hint "Needs HTTPS or localhost and the installed service worker." for `unsupported`, and under it two `<input type="time">` fields labelled "Quiet hours from" and "to" with "Notifications arrive without sound in this window. Uses this browser's time zone."
- [x] **Step 4: Run** `pnpm --dir web test` and `pnpm --dir web lint`. Expected: PASS (the build still fails to compile `agentAlerts.ts` until Task 7; if lint or tsc fails only there, continue).
- [ ] **Step 5: Commit** `feat(web): push subscription switch and quiet hours`.

### Task 7: Attended close, load-time sync, remove polling

**Files:**
- Create: `web/src/features/agent/agentPushAlerts.ts`, `web/src/features/agent/agentPushAlerts.test.tsx`
- Delete: `web/src/features/agent/agentAlerts.ts`, `agentAlerts.test.tsx`
- Modify: `web/src/features/shell/AppLayout.tsx` (replace `useAgentAlerts` with `useAgentPushAlerts`), `web/src/api/queries.ts` (remove `useAgentAttention`, its query key and the two poll constants if nothing else uses them)

**Interfaces:**
- Produces: `useAgentPushAlerts(): void`. It calls `syncPush` once on mount with the stored quiet hours; listens for `{ type: "agent-push", displayId, tag }` on `navigator.serviceWorker`; when the open task (route `/p/$prefix/tasks/$id`, as in the old hook) matches `displayId` case-insensitively it closes notifications with that `tag` after 10 000 ms; when a task is opened it closes every notification whose `data.displayId` matches.

- [x] **Step 1: Write failing tests** with fake timers and a fake registration: `closes the notification 10 seconds after a push for the open task`, `leaves other tasks alone`, `closes matching notifications when the task is opened`, `syncs once on mount`, `does nothing without a service worker`.
- [x] **Step 2: Run** `pnpm --dir web test -- agentPushAlerts`. Expected: FAIL.
- [x] **Step 3: Implement the hook, swap it into `AppLayout`, delete the old hook and its test, remove `useAgentAttention`.** Keep `GET /api/v1/agent-sessions/attention` on the server untouched. Search `web/e2e` and `web/src` for `agentNotifications` and `attentionLabel`; remove remaining uses.
- [x] **Step 4: Run** `make ci`. Expected: all green, `openapi-check` clean.
- [x] **Step 5: Run** `make web-e2e` and `make web-size`. Expected: PASS and under the budget.
- [ ] **Step 6: Commit** `feat(web): close pushed notifications for the open task, drop polling`.

### Task 8: Docs and the manual check

**Files:**
- Modify: `AGENTS.md` (status paragraph for Web Push, linking the spec and this plan), `README.md` and `deploy/README.md` only where they describe notifications or config keys (add `push.subject` / `FUDA_PUSH_SUBJECT`)

- [x] **Step 1: Update the docs** and tick this plan's boxes.
- [ ] **Step 2: Run** `make ci`. Expected: green. Quote the result.
- [ ] **Step 3: Run** `make preview TASK=<task ID>` in the worktree and give the owner the URL as a Markdown link and in a code block.
- [ ] **Step 4: Manual check by the owner on Android Chrome 156** (after `make deploy` or on the preview over HTTPS): turn the switch on and accept the prompt; start an agent, close every fuda tab, lock the screen, and confirm Needs you, Your turn and Failed each arrive and open the Agent tab; set quiet hours around now and confirm the notification arrives without sound or vibration (if it still vibrates, add `vibrate: []` to `push-sw.js` for silent pushes); with a tab open on the task confirm one notification that closes after 10 seconds; switch off and confirm nothing arrives.
- [ ] **Step 5: Commit** `docs: Web Push status and configuration`.
