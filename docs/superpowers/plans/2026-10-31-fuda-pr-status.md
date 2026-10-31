# Pull Request Status Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store the GitHub status of every recorded pull request, keep it fresh for a set time after it is recorded, and show it with the PR number in the task list and the task detail.

**Architecture:** New nullable status columns on `pull_requests`, written by store methods that never touch activity or the task's `updated_at`. A small `internal/prwatch` package owns the 30-second loop, the one-off check after a PR is recorded, and the refresh run when a detail opens; it calls a new `Check` method on the existing gh client (`internal/agent/github.go`), with canned answers in stub mode. The list row gets a compact `pr_badges` array loaded in one query per page; the web UI renders both from one shared status component.

**Tech Stack:** Go 1.26, SQLite (modernc), goose, Huma v2, MCP Go SDK, cobra; React 19, TanStack Query, lucide-react, Vitest + Testing Library, Playwright.

**Spec:** `docs/superpowers/specs/2026-10-31-fuda-pr-status-design.md`

## Global Constraints

- Status values: `state` is `OPEN` / `CLOSED` / `MERGED`; `checks` is `passing` / `failing` / `pending` / `none`; `mergeable` is `MERGEABLE` / `CONFLICTING` / `UNKNOWN`; plus `is_draft`. All null until the first successful check.
- Checks rollup follows `ghView.status`: any failing → `failing`, else any unfinished → `pending`, else `passing`; empty rollup → `none`.
- Watch interval 30 seconds (constant). Watch time setting: minutes, default 30 when unset, range 0..240, 0 = no automatic watch. Out of range → `store.ErrInvalid` (422).
- Recording a PR (new or repeat) sets `watch_until = now + watch time` (NULL when 0) and triggers one background check. `MERGED`, `CLOSED` and gh "not found" clear `watch_until`. A failed check keeps status and watch.
- Refresh (`POST /api/v1/tasks/{id}/pull-requests/refresh`) checks PRs that are not watching, not `MERGED`, and not checked in the last 30 seconds; gh failures never fail the call.
- Status writes add no activity, no event, and do not change `tasks.updated_at` or `pull_requests.updated_at`. They are not exported; import leaves them NULL.
- No gh call on `GET /api/v1/tasks`, `GET /api/v1/tasks/{id}`, MCP `get_task` or `fuda task show`.
- `PATCH /api/v1/settings` is partial: absent field = unchanged. Saving only `pr_watch_minutes` never runs the refine model probe.
- Stub (`FUDA_AGENT_STUB=1`) status by last digit of the PR number: 1,0 open/passing/mergeable; 2 open/failing/mergeable; 3 open/pending/UNKNOWN; 4 draft/pending/conflicting; 5 open/none/conflicting; 6 merged; 7 closed; 8 error; 9 not found. Stub `View`/`Merge` still return not found.
- Web strings (exact): detail words joined by ` · `: `Open`, `Draft`, `Merged`, `Closed`; `✓ Checks passing`, `✗ Checks failing`, `● Checks pending` (nothing for `none`); `Mergeable`, `Conflicts`, `Checking mergeability`. Time: `Watching, checked <relative>` / `checked <relative>`; never checked: `Status unknown`. Row title: `#<n> ` + the same words without the CI glyphs. Preferences label `Pull request watch`, unit `minutes`, hint `After a pull request is recorded, fuda checks its status on GitHub every 30 seconds for this long. 0 turns watching off. Up to 240.`
- Icons (lucide): `GitPullRequest` open, `GitPullRequestDraft` draft, `GitMerge` merged, `GitPullRequestClosed` closed. Colors: green open, gray draft, purple merged, red closed; marks ✓ green, ✗ red, ● amber. Merged/closed show no CI mark and no mergeability.
- Never write fuda task IDs into the repository (code, docs, commits, branch names, PR text).
- Each task ends with `make ci` green (run outside the sandbox if `golangci-lint` or `pnpm` caches are denied). API changes need `make openapi` and the regenerated `web/openapi.json` and `web/src/api/schema.d.ts` committed.

## Review Focus

- Settings PATCH from the existing refine form (`{refine_model}` only) must not reset the watch time, and a PATCH with only `pr_watch_minutes` must not clear the refine model or probe it. (Task 2 tests.)
- A PR unlinked while its check is in flight: recording the result for a missing row is a no-op, not an error or a resurrected row. (Task 1 test `TestRecordPullRequestCheckMissingRow`.)
- gh hanging: each check has a 20-second timeout so one stuck PR cannot stall the loop past its tick; ticks do not pile up. (Task 4 test with a blocking fake.)
- A large task list: badges come from one query per page and tasks without PRs get an empty list, not null. (Task 3 test.)
- Clicking a PR number in a list row opens GitHub but does not select or open the row. (Task 7 test.)

---

### Task 1: Status columns, watch and check records in the store

**Files:**
- Create: `internal/store/migrations/00009_pull_request_status.sql`, `internal/store/prstatus.go`, `internal/store/prstatus_test.go`
- Modify: `internal/model/model.go` (`PullRequest`, new `PRCheck` and constants), `internal/store/pullrequest.go` (`loadPullRequests`, `LinkPullRequest`), `internal/store/settings.go` (watch setting)
- Test: `internal/store/prstatus_test.go`, `internal/store/settings_test.go`

**Interfaces:**
- Produces (model):
  - `type PRCheck struct { State string; IsDraft bool; Checks string; Mergeable string }`
  - constants `PRStateOpen/Closed/Merged = "OPEN"/"CLOSED"/"MERGED"`, `PRChecksPassing/Failing/Pending/None`, `PRMergeable/PRConflicting/PRMergeUnknown = "MERGEABLE"/"CONFLICTING"/"UNKNOWN"`
  - `PullRequest` gains `State *string json:"state"`, `IsDraft bool json:"is_draft"`, `Checks *string json:"checks"`, `Mergeable *string json:"mergeable"`, `CheckedAt *time.Time json:"checked_at"`, `WatchUntil *time.Time json:"watch_until"`, `Watching bool json:"watching"` (computed at load: `watch_until > time.Now()`).
  - `const DefaultPRWatchMinutes = 30`, `MaxPRWatchMinutes = 240`
- Produces (store):
  - `func (s *Store) PRWatchMinutes(ctx context.Context) (int, error)` (30 when unset)
  - `func (s *Store) SetPRWatchMinutes(ctx context.Context, actor string, minutes int) error` (ErrInvalid outside 0..240; key `pr_watch_minutes`)
  - `func (s *Store) ListWatchedPullRequests(ctx context.Context, now time.Time) ([]model.PullRequest, error)` (watch_until > now, oldest first)
  - `func (s *Store) GetPullRequest(ctx context.Context, prID string) (*model.PullRequest, error)` (ErrNotFound)
  - `func (s *Store) RecordPullRequestCheck(ctx context.Context, prID string, c model.PRCheck, at time.Time) error` (MERGED/CLOSED also clear watch_until; missing row → nil)
  - `func (s *Store) StopPullRequestWatch(ctx context.Context, prID string) error` (missing row → nil)
  - `LinkPullRequest` keeps its signature and also sets `watch_until` from the setting, on insert and on conflict.

- [x] **Step 1: Write the failing tests**

In `prstatus_test.go`:
- `TestLinkPullRequestStartsWatch`: link with the default setting; `GetTask` shows `WatchUntil` within a minute of now+30m, `Watching == true`, all status fields nil, `CheckedAt == nil`.
- `TestLinkPullRequestAgainRestartsWatch`: set `watch_until` to the past with a direct `UPDATE`, link the same URL again; `Watching == true` again.
- `TestLinkPullRequestWatchOff`: `SetPRWatchMinutes(ctx, "me", 0)`, link; `WatchUntil == nil`, `Watching == false`.
- `TestRecordPullRequestCheck`: record `PRCheck{State: "OPEN", Checks: "failing", Mergeable: "MERGEABLE"}`; detail shows those values, `CheckedAt` set; the task's `updated_at`, the PR's `updated_at`, the activity count and the event count are unchanged.
- `TestRecordPullRequestCheckMergedStopsWatch`: record `State: "MERGED"`; `WatchUntil == nil`. Same for `CLOSED`.
- `TestRecordPullRequestCheckMissingRow`: unknown PR ID returns nil and inserts nothing.
- `TestListWatchedPullRequests`: two PRs, one with `watch_until` in the past; only the other is listed. `StopPullRequestWatch` removes it from the list.

In `settings_test.go`:
- `TestPRWatchMinutes`: unset → 30; set 0 → 0; set 240 → 240; set -1 and 241 → `errors.Is(err, ErrInvalid)`.

- [x] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/store -run 'PRWatch|PullRequestCheck|WatchedPull|LinkPullRequest' -v`
Expected: FAIL (undefined methods and fields).

- [x] **Step 3: Implement**

Migration adds six nullable columns (`state TEXT`, `is_draft INTEGER`, `checks TEXT`, `mergeable TEXT`, `checked_at TEXT`, `watch_until TEXT`) and an index on `watch_until`; Down drops them. `LinkPullRequest` reads the setting inside its transaction. Snapshot export/import code is not changed (status stays out of export).

- [x] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/store -v`
Expected: PASS, including the existing pull request and export tests.

- [x] **Step 5: Commit**

```bash
git add internal/store internal/model
git commit -m "feat(store): store pull request status and watch end"
```

### Task 2: Partial settings PATCH with the watch time

**Files:**
- Modify: `internal/model/refine.go` (`Settings`, `UpdateSettingsInput`), `internal/refine/manager.go` (`Settings`, `UpdateSettings`), `internal/client/client.go` (unchanged signature, new fields flow through), `web/openapi.json`, `web/src/api/schema.d.ts`, `web/src/api/mutations.ts` (`useUpdateSettings`), `web/src/features/preferences/ServerSection.tsx` (call site only)
- Test: `internal/refine/manager_test.go`, `internal/server/api_refine_test.go` (or the existing settings API test file)

**Interfaces:**
- Consumes: `Store.PRWatchMinutes`, `Store.SetPRWatchMinutes` (Task 1)
- Produces:
  - `model.Settings` gains `PRWatchMinutes int json:"pr_watch_minutes"`
  - `model.UpdateSettingsInput{ RefineModel *string json:"refine_model,omitempty"; PRWatchMinutes *int json:"pr_watch_minutes,omitempty" }` (both optional)
  - web: `useUpdateSettings()` mutation takes `{ refine_model?: string; pr_watch_minutes?: number }`

- [x] **Step 1: Write the failing tests**

- `TestUpdateSettingsWatchOnly` (refine manager, with a runner whose `CheckModel` fails the test if called): stored refine model `sonnet`; update `{PRWatchMinutes: 10}`; result has `RefineModel == "sonnet"` and `PRWatchMinutes == 10`.
- `TestUpdateSettingsRefineOnlyKeepsWatch`: watch set to 10; update `{RefineModel: ""}`; watch still 10, refine model cleared.
- `TestUpdateSettingsWatchOutOfRange`: `{PRWatchMinutes: 241}` → `ErrInvalid`; via HTTP → 422.
- `TestSettingsDefaultWatch`: fresh store → `PRWatchMinutes == 30`.

- [x] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/refine ./internal/server -run Settings -v`
Expected: FAIL.

- [x] **Step 3: Implement**

`UpdateSettings` handles each non-nil field; the refine probe runs only for a non-nil, non-empty `RefineModel`. Run `make openapi`. Change `ServerSection` to call `update.mutate({ refine_model: draft.trim() })` (no behavior change yet).

- [x] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/refine ./internal/server && pnpm --dir web test -- ServerSection`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal web/openapi.json web/src
git commit -m "feat(server): make the settings update partial and add the PR watch time"
```

### Task 3: PR badges on list rows

**Files:**
- Modify: `internal/model/model.go` (`Task`), `internal/store/list.go` (`ListTasks`), `internal/store/prstatus.go` (loader), `web/openapi.json`, `web/src/api/schema.d.ts`
- Test: `internal/store/prstatus_test.go`

**Interfaces:**
- Produces:
  - `type PRBadge struct { Number int64 json:"number"; URL string json:"url"; State *string json:"state"; IsDraft bool json:"is_draft"; Checks *string json:"checks"; Mergeable *string json:"mergeable"; Watching bool json:"watching" }`
  - `Task` gains `PRBadges []PRBadge json:"pr_badges,omitempty" required:"false"`; `ListTasks` always fills it (empty slice for no PRs).
  - `func loadPRBadges(tx *sql.Tx, taskIDs []string) (map[string][]model.PRBadge, error)` (one `WHERE task_id IN (...)` query, oldest first)

- [x] **Step 1: Write the failing test**

`TestListTasksPRBadges`: three tasks, task 1 with two PRs (one with a recorded check `OPEN/failing`), task 2 with none. `ListTasks` gives task 1 two badges in record order with the check values and `Watching == true`, task 2 a non-nil empty slice.

- [x] **Step 2: Run test to verify it fails**

Run: `go test ./internal/store -run PRBadges -v`
Expected: FAIL.

- [x] **Step 3: Implement** the loader and call it once per page inside the `ListTasks` read transaction. Run `make openapi`.

- [x] **Step 4: Run tests to verify they pass**

Run: `go test ./internal/store ./internal/server`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal web/openapi.json web/src/api/schema.d.ts
git commit -m "feat(store): list each task's pull requests with their status"
```

### Task 4: gh Check, stub statuses and the watcher

**Files:**
- Modify: `internal/agent/github.go`, `internal/agent/github_test.go`, `internal/agent/testdata/` (a draft fixture), `internal/cli/server_agent.go` (`newGitHub` returns `agent.GitHubClient`; `newAgentManager` takes it)
- Create: `internal/prwatch/watcher.go`, `internal/prwatch/watcher_test.go`

**Interfaces:**
- Consumes: Task 1 store methods and `model.PRCheck`
- Produces (agent):
  - `type PRChecker interface { Check(ctx context.Context, url string) (model.PRCheck, error) }` (`store.ErrNotFound` when GitHub does not know the PR)
  - `type GitHubClient interface { GitHub; PRChecker }`; `NewGH` returns `GitHubClient`; `UnavailableGitHub` gains `Check` returning `Err`
  - `type StubGitHub struct{ NotFoundGitHub }` with `Check` per the stub table
- Produces (prwatch):
  - `const Interval = 30 * time.Second`, `checkTimeout = 20 * time.Second`
  - `func New(ctx context.Context, st *store.Store, c agent.PRChecker, now func() time.Time) *Watcher` (ctx bounds background checks)
  - `func (w *Watcher) Run(every time.Duration)` (until ctx ends)
  - `func (w *Watcher) Tick(ctx context.Context)` (checks every watched PR once, sequentially)
  - `func (w *Watcher) CheckSoon(prID string)` (background, one check)
  - `func (w *Watcher) Refresh(ctx context.Context, prs []model.PullRequest)` (waits; applies the refresh skip rules)

- [x] **Step 1: Write the failing tests**

`github_test.go`:
- `TestCheckParses`: fixtures `pr_failing`→`{OPEN,false,failing,…}`, `pr_pending`→pending, `pr_success`→passing, `pr_empty_rollup`→none, `pr_conflict`→`Mergeable CONFLICTING`, new `pr_draft`→`IsDraft true`; args are `pr view <url> --json number,title,state,isDraft,mergeable,mergeStateStatus,statusCheckRollup`.
- `TestViewUnchanged`: existing `TestViewParsesChecks` keeps passing (update its expected args only if `View` shares the new field list).
- `TestStubCheck`: numbers 11, 20, 2, 3, 4, 5, 6, 7 give the table's values; 8 a non-NotFound error; 9 `store.ErrNotFound`; `View` and `Merge` still `ErrNotFound`.

`watcher_test.go` (fake checker keyed by URL, real store via a test store helper):
- `TestTickRecordsAndStops`: watched PRs returning OPEN and MERGED; after `Tick`, the first has status and still watches, the second has status and no watch.
- `TestTickNotFoundStops` and `TestTickErrorKeepsWatch` (previous status kept).
- `TestTickTimeout`: a checker that blocks until its ctx ends; `Tick` returns within `checkTimeout` plus slack per PR (use a shortened timeout through an unexported field for the test).
- `TestRefreshSkips`: PRs watching, `MERGED`, checked 10 s ago, checked 2 min ago, `CLOSED` checked 2 min ago, never checked; only the last three are checked.
- `TestCheckSoon`: after `CheckSoon`, the status appears (poll the store with a deadline).

- [x] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/agent ./internal/prwatch -v`
Expected: FAIL.

- [x] **Step 3: Implement**

`ghView` gains `IsDraft`; one parse feeds both `status(url)` and a new `check()`. `newGitHub` returns `agent.StubGitHub{}` in stub mode. Log check failures with `slog.Warn` including the URL.

- [x] **Step 4: Run tests to verify they pass**

Run: `go test -race ./internal/agent ./internal/prwatch ./internal/cli`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal/agent internal/prwatch internal/cli
git commit -m "feat(prwatch): watch recorded pull requests on GitHub"
```

### Task 5: Server wiring, refresh endpoint, CLI and MCP text

**Files:**
- Modify: `internal/server/server.go` (`Options.PRWatch *prwatch.Watcher`), `internal/server/api_task.go` (link triggers `CheckSoon`; refresh endpoint), `internal/client/client.go` (`RefreshPullRequests`), `internal/cli/server.go` (build watcher, `go watcher.Run(prwatch.Interval)`), `internal/model/model.go` (text helper), `internal/mcp/render.go`, `internal/cli/task.go`, `web/openapi.json`, `web/src/api/schema.d.ts`
- Test: `internal/server/api_task_test.go` (or the existing pull request API test), `internal/mcp/render_test.go`, `internal/cli/task_test.go`, `internal/model/model_test.go`

**Interfaces:**
- Consumes: Task 4 `Watcher`
- Produces:
  - `POST /api/v1/tasks/{id}/pull-requests/refresh` → 200 with `TaskDetail` (operation ID `refresh-pull-requests`); without a watcher it returns the detail unchanged
  - `func (c *Client) RefreshPullRequests(ctx context.Context, id string) (*model.TaskDetail, error)`
  - `func PRStatusText(p PullRequest, loc *time.Location) string` in `internal/model`: `""` when `CheckedAt == nil`, else e.g. `open, checks failing, mergeable (checked 2026-10-31 21:40)`; draft reads `draft`; merged/closed omit checks and mergeability; `none` omits checks; `UNKNOWN` reads `checking mergeability`; `CONFLICTING` reads `conflicts`.

- [x] **Step 1: Write the failing tests**

- `TestPRStatusText`: the cases above with `time.UTC`.
- `TestLinkPullRequestChecksSoon` (server, watcher with fake checker): POST a PR; the fake receives the normalized URL within a deadline.
- `TestRefreshPullRequests`: a never-checked PR; POST refresh returns a detail whose PR has `checked_at`; with a checker that errors, still 200 and fields unchanged; unknown task 404.
- `TestGetTaskRunsNoCheck`: GET task and GET list never call the fake checker.
- MCP and CLI render tests: a checked PR line ends with the status text; an unchecked line is unchanged.

- [x] **Step 2: Run tests to verify they fail**

Run: `go test ./internal/model ./internal/server ./internal/mcp ./internal/cli -run 'PRStatus|PullRequest|Render' -v`
Expected: FAIL.

- [x] **Step 3: Implement** and run `make openapi`. The link handler finds the PR's ID in the returned detail by the URL from `store.NormalizePRURL(in.Body.URL)` and calls `CheckSoon` with it. The refresh handler loads the detail, calls `Refresh` with its PRs, then loads the detail again. In `runServer`, create the gh client once and pass it to both the agent manager and the watcher.

- [x] **Step 4: Run tests to verify they pass**

Run: `make test`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add internal web/openapi.json web/src/api/schema.d.ts
git commit -m "feat(server): check pull requests after recording and on refresh"
```

### Task 6: Shared PR status component and list rows

**Files:**
- Create: `web/src/features/pull-requests/prStatus.ts`, `web/src/features/pull-requests/prStatus.test.ts`, `web/src/features/pull-requests/PRStatusIcon.tsx`, `web/src/features/pull-requests/PRStatus.module.css`
- Modify: `web/src/features/tasks/TaskRow.tsx`, `web/src/features/tasks/TaskRow.module.css`, `web/src/api/queries.ts` (`taskRefetchInterval`)
- Test: `web/src/features/tasks/TaskList.test.tsx` (or a new `TaskRow.test.tsx`), `web/src/api/queries.test.ts` if it exists, else alongside

**Interfaces:**
- Produces:
  - `type PRStatusLike = { number: number; state?: string | null; is_draft?: boolean; checks?: string | null; mergeable?: string | null; watching?: boolean }`
  - `prStateKey(pr): "open" | "draft" | "merged" | "closed" | null`
  - `prWords(pr, { glyphs: boolean }): string` (the Global Constraints strings, joined by ` · `; `""` when never checked)
  - `checkMark(pr): "✓" | "✗" | "●" | null` (null for merged/closed/none/unchecked)
  - `<PRStatusIcon pr={pr} size={13} />` (lucide icon with `data-state`, `aria-hidden`)

- [x] **Step 1: Write the failing tests**

- `prStatus.test.ts`: open/failing/mergeable → `Open · ✗ Checks failing · Mergeable` with glyphs and `Open · Checks failing · Mergeable` without; draft/pending/conflicting → `Draft · ● Checks pending · Conflicts`; open/none/UNKNOWN → `Open · Checking mergeability`; merged → `Merged`; closed → `Closed`; unchecked → `""`. `checkMark` for each.
- Row test: a task with badges `#43` (open, failing) and `#41` (merged) renders `#43` with `✗` and `#41` with no mark, link `href`s are the URLs with `target="_blank"`, title `#43 Open · Checks failing · Mergeable`; clicking `#43` does not call `onSelect` or `onOpen`. A badge never checked renders `#12` alone.
- `taskRefetchInterval`: a list with no agent state but a watching badge → 10 000; with none → 30 000.

- [x] **Step 2: Run tests to verify they fail**

Run: `pnpm --dir web test -- prStatus TaskList queries`
Expected: FAIL.

- [x] **Step 3: Implement**

Badges go after the agent badge and before the parent. The link stops click and double-click propagation. In the stacked (phone) layout the badges sit on the second line with the chips.

- [x] **Step 4: Run tests to verify they pass**

Run: `pnpm --dir web lint && pnpm --dir web test`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): show pull request status on task rows"
```

### Task 7: Detail section status, refresh on open, detail polling

**Files:**
- Modify: `web/src/features/task-detail/PullRequests.tsx`, `web/src/features/task-detail/PullRequests.module.css`, `web/src/api/mutations.ts` (`useRefreshPullRequests`), `web/src/api/queries.ts` (`useTask` interval)
- Test: `web/src/features/task-detail/PullRequests.test.tsx`

**Interfaces:**
- Consumes: Task 6 helpers and icon; Task 5 refresh endpoint
- Produces: `useRefreshPullRequests()` mutation `(id: string)` that writes the returned detail into `queryKeys.task(id)` and invalidates the task lists.

- [x] **Step 1: Write the failing tests**

- Watched PR checked 20 s ago: row shows the icon, `Open · ✗ Checks failing · Mergeable` and `Watching, checked just now` (use `relativeTime`).
- Not watched, checked 2 h ago: `checked 2h ago`.
- Never checked: `Status unknown`.
- Mounting the section posts to `/api/v1/tasks/MOD-1/pull-requests/refresh` once; a re-render with a new detail object for the same task does not post again; a different task posts again.
- Existing tests (remove confirmation, Open agent session, Paseo button) still pass.
- `useTask` interval: a detail with a watching PR refetches at 10 000; otherwise the existing refine rule.

- [x] **Step 2: Run tests to verify they fail**

Run: `pnpm --dir web test -- PullRequests`
Expected: FAIL.

- [x] **Step 3: Implement**

The refresh is fired from an effect keyed on the task's display ID. The relative time carries the absolute time in its `title`.

- [x] **Step 4: Run tests to verify they pass**

Run: `pnpm --dir web lint && pnpm --dir web test`
Expected: PASS.

- [x] **Step 5: Commit**

```bash
git add web/src
git commit -m "feat(web): show pull request status in the task detail"
```

### Task 8: Preferences field, e2e and docs

**Files:**
- Modify: `web/src/features/preferences/ServerSection.tsx`, `web/src/features/preferences/ServerSection.test.tsx`, `docs/superpowers/specs/2026-10-30-fuda-pull-requests-design.md` (non-goal pointer), `AGENTS.md` (Status), this plan (checkboxes)
- Create: `web/e2e/pr-status.spec.ts`

**Interfaces:**
- Consumes: Task 2 `useUpdateSettings({ pr_watch_minutes })`

- [x] **Step 1: Write the failing tests**

- `ServerSection.test.tsx`: the `Pull request watch` field shows the stored value (30); saving 10 PATCHes `{ pr_watch_minutes: 10 }` only, and the refine `Checking…` label never appears; 300 shows the server's 422 message.
- `pr-status.spec.ts` (stub server): record PRs `.../pull/41`, `/42`, `/46` on a seeded task through the API with `X-Fuda-Actor: e2e`; the list row shows `#41 ✓`, `#42 ✗`, `#46` with the merged icon and no mark (poll with `expect` until they appear); the detail shows `Merged` for `#46` and `Watching, checked` for `#41`.

- [x] **Step 2: Run tests to verify they fail**

Run: `pnpm --dir web test -- ServerSection` then `make web-e2e`
Expected: FAIL on the new cases.

- [x] **Step 3: Implement** the field (number input, min 0, max 240, its own Save button) and the docs edits: in the pull requests design's non-goal add "Now covered by `2026-10-31-fuda-pr-status-design.md`."; in AGENTS.md Status add a sentence naming this spec and plan.

- [x] **Step 4: Run all checks**

Run: `make ci && make web-e2e`
Expected: both pass.

- [x] **Step 5: Commit**

```bash
git add web docs AGENTS.md
git commit -m "feat(web): set the pull request watch time in Preferences"
```
