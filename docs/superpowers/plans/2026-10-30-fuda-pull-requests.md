# Pull Requests Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Record the pull requests opened for a task (URL, number, branch, Paseo agent), find the task from a PR URL, `#<n>` or branch, and show the PRs in the task detail.

**Architecture:** A `pull_requests` table owned by `internal/store`, with link/unlink in transactions that write activity and events like relations. The filter language gains `pr:` and `branch:`, and search gains exact PR and branch stages before full text. API, client, MCP (`link_pull_request`, with branch and agent filled in only by the stdio server), CLI (`fuda pr add/remove`), export and the web detail section are thin layers over the store.

**Tech Stack:** Go 1.26, SQLite (modernc), goose, Huma v2, MCP Go SDK, cobra; React 19, TanStack Query, Vitest + Testing Library.

**Spec:** `docs/superpowers/specs/2026-10-30-fuda-pull-requests-design.md`

## Global Constraints

- URL accepted: `http`/`https`, path ending in `/pull/<digits>` with an optional trailing slash, query or fragment dropped. Stored as `scheme://host/owner/repo/pull/<n>`. Anything else is `store.ErrInvalid` (422).
- One row per `(task_id, url)`. Re-recording updates non-empty `branch` / `agent_id` and `updated_at`, writes no activity and no event.
- Activity field `pull_request`, value = normalized URL. Events `pull_request.added` / `pull_request.removed`. The task's own `updated_at` is not changed.
- Local fill-in (stdio MCP and CLI only): branch from `git rev-parse --abbrev-ref HEAD` in the working directory when not given, empty on failure or when it is `HEAD`, `main` or `master`. Agent ID from `PASEO_AGENT_ID`. The HTTP `/mcp` endpoint never fills in.
- Search hit order: display ID, then PR URL / `#<n>`, then branch, then full text, each task once. `#<n>` and URL tokens are not full-text input. A bare number is not a PR number.
- PR data is not added to `tasks_fts`.
- Web strings (exact): section heading `Pull requests`, activity `linked PR #<n>` / `unlinked PR #<n>` (prefixed by the actor like other entries), remove confirmation `Remove PR #<n> from this task?`.
- Never write fuda task IDs into the repository (code, docs, commits, branch names, PR text).
- Each task ends with `make ci` green (run outside the sandbox if `golangci-lint` or `pnpm` caches are denied).

## Review Focus

- A PR URL pasted with `/files`, `/commits` or `#issuecomment-…` after the number: users copy those from the browser. Expect it to normalize to the PR, not 422. (Task 1 test `TestNormalizePRURL` covers `/files`.)
- `branch:` value containing `/` (`feature/x`): the filter tokenizer must keep it as one value. (Task 2 test.)
- Removing a PR row that belongs to a different task than the one in the path: must be 404, not a silent delete across tasks. (Task 1 test.)
- Importing a version 2 snapshot (no `pull_requests`) after the version bump: must still import. (Task 3 test.)
- Deleting a task with PRs: rows go with it (`ON DELETE CASCADE` needs `foreign_keys` on, which the store already sets; Task 1 test asserts it).

---

### Task 1: Store, model and migration

**Files:**
- Create: `internal/store/migrations/00006_pull_requests.sql`, `internal/store/pullrequest.go`, `internal/store/pullrequest_test.go`
- Modify: `internal/model/model.go` (types, `TaskDetail`), `internal/store/task.go` (`GetTask` loads PRs)

**Interfaces:**
- Produces:
  - `model.PullRequest{ID, TaskID, URL string; Number int64; Branch, AgentID, Actor string; CreatedAt, UpdatedAt time.Time}` with JSON names `id, task_id, url, number, branch, agent_id, actor, created_at, updated_at`.
  - `model.LinkPullRequestInput{URL string \`json:"url"\`; Branch string \`json:"branch,omitempty"\`; AgentID string \`json:"agent_id,omitempty"\`}`.
  - `TaskDetail.PullRequests []model.PullRequest \`json:"pull_requests"\`` (oldest first, never nil).
  - `store.NormalizePRURL(raw string) (url string, number int64, err error)` (err wraps `ErrInvalid`). Exported because query/search (Task 2) and the client-side fill-in reuse it.
  - `(*Store).LinkPullRequest(ctx, actor string, id model.DisplayID, in model.LinkPullRequestInput) (created bool, err error)`.
  - `(*Store).UnlinkPullRequest(ctx, actor string, id model.DisplayID, prID string) error` (`ErrNotFound` when the row does not exist on that task).

- [x] **Step 1: Write the failing tests** in `pullrequest_test.go`:
  - `TestNormalizePRURL`: table. `https://github.com/o/r/pull/33` → same, 33. `https://github.com/o/r/pull/33/` and `…/pull/33/files` and `…/pull/33?x=1#y` → `https://github.com/o/r/pull/33`, 33. `ftp://…/pull/1`, `https://github.com/o/r/issues/3`, `https://github.com/o/r/pull/abc`, `""` → `errors.Is(err, ErrInvalid)`.
  - `TestLinkPullRequest`: link `…/pull/33` with branch `b1`, agent `a1` → `created == true`; `GetTask` has one PR with those values and number 33; activity has a `pull_request` row with `new_value` = URL; events table has one `pull_request.added`.
  - `TestLinkPullRequestAgainUpdates`: link twice, second with branch `b2` and empty agent → `created == false`, one row, branch `b2`, agent still `a1`, still exactly one activity row and one event.
  - `TestLinkPullRequestSameURLTwoTasks`: same URL on two tasks → both have it.
  - `TestUnlinkPullRequest`: unlink removes the row, writes activity with `old_value` = URL and a `pull_request.removed` event. Unlinking with the ID of a PR on another task → `ErrNotFound` and the row still exists.
  - `TestDeleteTaskRemovesPullRequests`: delete the task, `SELECT count(*) FROM pull_requests` is 0.

- [x] **Step 2: Run** `go test ./internal/store -run 'PullRequest|NormalizePRURL'` → FAIL (undefined).

- [x] **Step 3: Migration** `00006_pull_requests.sql`: table per spec 3.1 (`id TEXT PRIMARY KEY`, `task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE`, `url TEXT NOT NULL`, `number INTEGER NOT NULL`, `branch TEXT NOT NULL DEFAULT ''`, `agent_id TEXT NOT NULL DEFAULT ''`, `actor TEXT NOT NULL`, `created_at`, `updated_at`), `UNIQUE (task_id, url)`, indexes on `url`, `number`, `branch`. Down drops it.

- [x] **Step 4: Implement** `pullrequest.go`: `NormalizePRURL` with `net/url` (find the `pull` segment followed by digits, keep `scheme://host/<segments up to the number>`), `loadPullRequests(tx, taskID)`, `LinkPullRequest` (`INSERT … ON CONFLICT (task_id, url) DO UPDATE SET branch = CASE WHEN excluded.branch <> '' THEN excluded.branch ELSE branch END, agent_id = …, updated_at = excluded.updated_at`; detect create by checking existence first in the same tx), `UnlinkPullRequest` (`DELETE … WHERE id = ? AND task_id = ?`). Use `appendActivity` / `appendEvent` with payload `{"display_id", "url", "number"}`. Wire `loadPullRequests` into `GetTask`.

- [x] **Step 5: Run** `go test -race ./internal/store` → PASS.

- [x] **Step 6: Commit** `feat(store): record pull requests on tasks`

### Task 2: Filters and search

**Files:**
- Modify: `internal/query/query.go`, `internal/query/query_test.go`, `internal/store/list.go` (`buildWhere`), `internal/store/search.go`, `internal/store/search_test.go`, `internal/store/list_test.go`

**Interfaces:**
- Consumes: `store.NormalizePRURL` (Task 1). `internal/query` must not import `internal/store`, so query only classifies tokens syntactically and the store normalizes.
- Produces:
  - `query.Filter` gains `PR, Branch []Term` (keys `pr`, `branch`) and `PRRefs []string` (bare `#<digits>` or `http(s)://…/pull/…` tokens, kept out of `Text`) and `Words []string` (bare words that also go into `Text`, for the branch stage).

- [x] **Step 1: Write the failing tests.**
  - `query_test.go`: `pr:33`, `-pr:#33`, `branch:feature/x` parse into `PR`/`Branch` terms (value `feature/x` kept whole). Bare `#33` and `https://github.com/o/r/pull/33` go to `PRRefs` and not `Text`. Bare `docs-x` goes to `Text` and `Words`. Bare `33` goes to `Text` only.
  - `list_test.go` `TestListFilterPullRequest`: task A with PR 33 on branch `b-a`, task B with PR 34. `pr:33` → A. `pr:#33` → A. `pr:https://github.com/o/r/pull/33/files` → A. `-pr:33` → B (and tasks without PRs). `branch:b-a` → A.
  - `search_test.go` `TestSearchPullRequestRefs`: `#33` → A first. The URL → A. `b-a` → A before any full-text hit. A task whose body contains `b-a` comes after A, and A appears once. `33` alone does not return A unless its text contains 33.
  - Invalid `pr:` value (`pr:abc`) → `ErrInvalid`.

- [x] **Step 2: Run** `go test ./internal/query ./internal/store -run 'Pull|PR'` → FAIL.

- [x] **Step 3: Implement.** Parser: keys and bare-token classification. `parseFilter` validates each `pr:` value (digits with optional `#`, or a URL that `NormalizePRURL` accepts; normalize URL values in place). `buildWhere`: `pr` → `t.id IN (SELECT task_id FROM pull_requests WHERE number = ? )` or `… WHERE url = ?`; `branch` → `t.id IN (SELECT task_id FROM pull_requests WHERE branch = ?)`, through the existing `add` helper. `SearchTasks`: after the display-ID stage, a PR stage for `PRRefs` (number or normalized URL) then a branch stage for `Words`, each with the rest of the filter applied and `seen` de-duplication, then full text. If `Text` is empty after removing PR refs, skip full text as the display-ID path does today.

- [x] **Step 4: Run** `go test -race ./internal/query ./internal/store` → PASS.

- [x] **Step 5: Commit** `feat(search): find tasks by pull request and branch`

### Task 3: Export and import

**Files:**
- Modify: `internal/model/model.go` (`SnapshotVersion = 3`, `TaskSnapshot.PullRequests`), `internal/store/data.go`, `internal/store/data_test.go`, `internal/cli/data.go` (Markdown export), `internal/cli/cli_test.go`

**Interfaces:**
- Consumes: `model.PullRequest` (Task 1).
- Produces: `TaskSnapshot.PullRequests []model.PullRequest \`json:"pull_requests"\``.

- [x] **Step 1: Write the failing tests.** `data_test.go`: export → import round trip keeps PR rows (all fields). A version 2 snapshot without `pull_requests` imports. A version 4 snapshot is rejected. Validation rejects a PR whose `task_id` is not the task it sits under. `cli_test.go`: Markdown export of a task with a PR contains a `Pull requests` list line with the URL and branch.
- [x] **Step 2: Run** `go test ./internal/store ./internal/cli -run 'Export|Import|Markdown'` → FAIL.
- [x] **Step 3: Implement.** Import accepts versions 1, 2 and 3. Export reads PRs oldest first per task.
- [x] **Step 4: Run** `go test -race ./internal/store ./internal/cli` → PASS.
- [x] **Step 5: Commit** `feat(data): export and import pull requests`

### Task 4: API and client

**Files:**
- Modify: `internal/server/api_task.go`, `internal/server/api_task_test.go`, `internal/client/client.go`, `internal/client/client_test.go`, `web/openapi.json` and `web/src/api/schema.d.ts` (regenerated with `make openapi`)

**Interfaces:**
- Consumes: Task 1 store methods.
- Produces:
  - `POST /api/v1/tasks/{id}/pull-requests` (operation `link-pull-request`, tag `pull-requests`), body `LinkPullRequestInput`, returns `TaskDetail`, 201 when created, 200 when updated.
  - `DELETE /api/v1/tasks/{id}/pull-requests/{pr_id}` (operation `unlink-pull-request`), 204.
  - `(*client.Client).LinkPullRequest(ctx, id string, in model.LinkPullRequestInput) (*model.TaskDetail, error)`, `(*client.Client).UnlinkPullRequest(ctx, id, prID string) error`.

- [x] **Step 1: Write the failing tests.** Server: POST creates (201, detail has the PR, actor from `X-Fuda-Actor`), POST again (200), bad URL (422), unknown task (404), DELETE (204), DELETE unknown PR (404). Client: round trip against the test server.
- [x] **Step 2: Run** `go test ./internal/server ./internal/client -run PullRequest` → FAIL.
- [x] **Step 3: Implement** handlers following `link-tasks` (Huma input struct with `Actor` header, `mapErr`). Run `make openapi`.
- [x] **Step 4: Run** `go test -race ./internal/server ./internal/client && make openapi-check` → PASS, no diff.
- [x] **Step 5: Commit** `feat(api): link pull requests to tasks`

### Task 5: MCP and CLI

**Files:**
- Create: `internal/client/localpr.go`, `internal/client/localpr_test.go` (local fill-in shared by stdio MCP and CLI)
- Modify: `internal/mcp/mcp.go`, `internal/mcp/tools.go`, `internal/mcp/render.go`, `internal/mcp/instructions.go`, `internal/mcp/mcp_test.go`, `internal/mcp/render_test.go`, `internal/server/server.go` (passes no fill-in), `internal/cli/mcp.go`, `internal/cli/root.go`, create `internal/cli/pr.go`, `internal/cli/task.go` (show), `internal/cli/cli_test.go`, `plugins/fuda/skills/fuda-workflow/SKILL.md`

**Interfaces:**
- Consumes: Task 4 client methods.
- Produces:
  - `client.LocalPRContext{Getenv func(string) string; GitBranch func() (string, error)}` and `func (l LocalPRContext) Fill(in model.LinkPullRequestInput) model.LinkPullRequestInput` applying the Global Constraints fill-in rule. `client.DefaultLocalPRContext()` uses `os.Getenv` and `git rev-parse --abbrev-ref HEAD` in the current directory.
  - `mcp.NewServer(c *client.Client, version string, opts ...Option) *mcp.Server` with `mcp.WithLocalPRContext(client.LocalPRContext) Option`. The server endpoint calls it without options. `fuda mcp stdio` passes `WithLocalPRContext(client.DefaultLocalPRContext())`.
  - MCP tool `link_pull_request`, input `{id, url, branch?}` (no agent field). Description: `Record a pull request opened for a task. Call it right after creating the PR; the URL is enough. ` + idNote.
  - CLI `fuda pr add <ID> <URL> [--branch B]`, `fuda pr remove <ID> <PR-ID>`.

- [x] **Step 1: Write the failing tests.**
  - `localpr_test.go` `TestLocalPRFill`: env `PASEO_AGENT_ID=a1`, git returns `b1` → branch `b1`, agent `a1`. Given branch `x` → kept `x`. Git returns `main`, `master`, `HEAD`, or an error → branch empty. No env → agent empty. Zero-value `LocalPRContext` → input unchanged.
  - `mcp_test.go`: with a fake `LocalPRContext`, `link_pull_request` records branch and agent. Without the option, it records only what the input gives and the agent is empty. `Instructions` contains `call link_pull_request`.
  - `render_test.go`: `renderTask` of a detail with a PR prints a `## Pull requests` section with URL, branch and agent ID.
  - `cli_test.go`: `pr add` then `task show` lists `#33`, the branch and the PR ID. `pr remove` removes it.
- [x] **Step 2: Run** `go test ./internal/client ./internal/mcp ./internal/cli -run 'LocalPR|PullRequest|Pr'` → FAIL.
- [x] **Step 3: Implement.** Instructions line becomes `Finishing work: after creating a pull request for a task, call link_pull_request with its URL. Comment the commit SHAs on the task.` Same change in the plugin skill's "During the work" / "Finishing" bullets. `get_task` description mentions pull requests.
- [x] **Step 4: Run** `go test -race ./internal/... ` → PASS.
- [x] **Step 5: Commit** `feat(mcp): record pull requests from agents`

### Task 6: Web UI

**Files:**
- Create: `web/src/features/task-detail/PullRequests.tsx`, `web/src/features/task-detail/PullRequests.test.tsx`
- Modify: `web/src/features/task-detail/TaskDetail.tsx` (render after `<Related>`), `web/src/features/task-detail/Activity.tsx`, `web/src/features/task-detail/Activity.test.tsx`, `web/src/api/mutations.tasks.ts` (`useUnlinkPullRequest`)

**Interfaces:**
- Consumes: `TaskDetail.pull_requests` from the regenerated schema (Task 4), `useOpenPaseoAgent`, `usePaseoStatus`.
- Produces: `PullRequests({ task }: { task: TaskDetail })`, `useUnlinkPullRequest()` taking `{ id: string; prId: string }` and invalidating `queryKeys.task(id)`.

- [x] **Step 1: Write the failing tests.**
  - `PullRequests.test.tsx`: no PRs → section not rendered. One PR → heading `Pull requests`, link text `#33` with `href` = URL and `target="_blank"`, `o/r` beside it, branch text, agent ID shortened to its first 8 characters with the full ID in `title`. Paseo enabled → a "Show in Paseo" button calls the open mutation with the full agent ID. Paseo disabled or no agent → no button. Remove button → confirm `Remove PR #33 from this task?` → DELETE called.
  - `Activity.test.tsx`: `field: "pull_request"` with `new_value` URL → `<actor> linked PR #33`. With `old_value` → `<actor> unlinked PR #33`.
- [x] **Step 2: Run** `pnpm --dir web test -- PullRequests Activity` → FAIL.
- [x] **Step 3: Implement** using `Section.module.css` like `Related`. Confirmation through the dialog component the app already uses for destructive actions (check `TaskHeader` delete). The open failure is reported by `useReportedMutation` as in the start dialog.
- [x] **Step 4: Run** `pnpm --dir web test && pnpm --dir web lint` → PASS.
- [x] **Step 5: Commit** `feat(web): show pull requests in task detail`

### Task 7: Docs and final check

**Files:**
- Modify: `AGENTS.md` (Status), `docs/superpowers/specs/2026-10-24-fuda-design.md` (one line under 4.5 and 4.7 pointing to the pull requests design)

- [x] **Step 1:** Add the Status paragraph naming the spec and this plan. Add the pointers.
- [x] **Step 2: Run** `make ci` → all green. Quote the result.
- [x] **Step 3: Run** `make preview TASK=<task ID>` (outside the sandbox) and check by hand: link a PR with `fuda pr add` against the preview, search `#<n>` and the branch, see the section and remove it.
- [x] **Step 4: Commit** `docs: record pull request tracking`
