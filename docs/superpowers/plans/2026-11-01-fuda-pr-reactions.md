# fuda PR reactions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** fuda reruns failed CI once, asks the owning agent session to fix CI or resolve conflicts, reports passing CI to it, and raises Needs you when the agent cannot get there in 2 attempts.

**Architecture:** The PR watcher (`internal/prwatch`) already records a reading per check. It now also reads the head commit and failing Actions runs, compares the previous reading with the new one, runs a pure `Decide` function over (previous, current, reaction state, turn ended), and executes the resulting actions through gh (`Rerun`) and `agent.Manager.Send`. Reaction state lives in new `pull_requests` columns, the owner-attention mark in a new `agent_sessions.attention` column that turns the badge into `needs_you`. Web Push (already on `main`) notifies on every badge change server-side; marking a session pushes through the same path.

**Tech Stack:** Go 1.26, SQLite (goose migrations), Huma v2, React 19 + TypeScript.

**Spec:** `docs/superpowers/specs/2026-11-01-fuda-pr-reactions-design.md`

## Global Constraints

- Reactions only for an open, non-draft pull request owned (`belongsTo`: `pr.AgentID == a.ID || (a.Branch != "" && pr.Branch == a.Branch)`) by a session of its task that is not `finished`, while the task's status category is not `done` or `canceled`, and the session has no attention mark.
- Conflicts are resolved by merging `origin/<base>`, never rebase / force push.
- Caps: 1 rerun per head commit; 2 fix requests per pull request; 2 resolve requests per pull request.
- Outstanding requests keep a pull request watched at most 24 hours after the request.
- Stub mode (`FUDA_AGENT_STUB=1`) and unavailable gh: no reactions, nothing else changes.
- Server writes carry actor `fuda`.
- Messages to agents and code comments in English; task comments written by fuda in English too (they are machine messages, like "Finished with agent sessions").
- No fuda task IDs in code, commits, branch names or PR text.
- Files end with a newline. One commit per task, Conventional Commits.
- `make ci` green before a task is called done.

## Review Focus

- A gh error or `UNKNOWN` mergeability between two conflicting readings must not reset the conflict record or count as a new conflict (Task 4 test `TestDecideUnknownKeepsConflictRecord`).
- A pull request owned by a finished session, or on a done task, must get no message even when its watch is restarted after a sibling merge (Task 5 test `TestReactSkipsFinishedSessionAndDoneTask`).
- The owner sending a message clears the mark and the PR counters, but fuda's own `Send` must not clear it (Task 3 test `TestSendClearsAttentionOnlyFromAPI` in `internal/server`).
- Watch minutes 0: restarts are no-ops and no reactions happen from the tick (Task 2 test `TestRestartWatchNoopWhenOff`).
- A session already in `failed` keeps the `failed` badge even when marked (Task 3 test `TestBadgeFailedWinsOverAttention`).

---

### Task 1: gh reads the head commit and failing runs, and reruns them

**Files:**
- Modify: `internal/model/model.go` (`PRCheck`)
- Modify: `internal/agent/github.go`
- Modify: `internal/agent/testdata/gh`, add `internal/agent/testdata/pr_failing_actions.json`
- Test: `internal/agent/github_test.go`

**Interfaces:**
- Produces:
  - `model.PRCheck` gains `HeadSHA string`, `BaseRef string` (`baseRefName`) and `FailedRuns []int64` (IDs of GitHub Actions runs with a failing check run of the head commit, deduplicated, ascending).
  - `agent.PRRerunner` interface: `Rerun(ctx context.Context, prURL string, runIDs []int64) error`.
  - `agent.GitHubClient` embeds `PRRerunner`. `NotFoundGitHub`/`StubGitHub` `Rerun` returns nil; `UnavailableGitHub.Rerun` returns `u.Err`.

- [x] **Step 1: Write the failing tests**

```go
func TestCheckReadsHeadAndFailedRuns(t *testing.T) {
	gh, args := stubGH(t, "pr_failing_actions")
	c, err := gh.Check(t.Context(), prURL)
	// err nil; c.HeadSHA == "abc123"; c.FailedRuns == []int64{11, 12}
	// (fixture: failing CheckRuns with detailsUrl .../actions/runs/12/job/1 and
	// .../actions/runs/11/job/2 and a second failing job of run 12; a passing run 13;
	// a failing StatusContext with targetUrl outside Actions, which adds nothing)
	// args file contains "headRefOid" and "detailsUrl" is not requested separately:
	// the --json field list is ghViewFields plus headRefOid.
}

func TestRerunCallsGhPerRun(t *testing.T) {
	gh, args := stubGH(t, "pr_failing_actions")
	err := gh.Rerun(t.Context(), prURL, []int64{11, 12})
	// err nil; args lines == "run rerun 11 --failed -R o/r", "run rerun 12 --failed -R o/r"
}
```

Existing fixtures gain `"headRefOid"` only where a test needs it; `TestViewParsesChecks` must keep passing unchanged.

- [x] **Step 2: Run** `go test ./internal/agent -run 'TestCheckReadsHeadAndFailedRuns|TestRerunCallsGhPerRun'` — expect FAIL (fields/method missing).

- [x] **Step 3: Implement**
  - `ghView` gains `HeadRefOid string \`json:"headRefOid"\``; rollup entries gain `DetailsURL string \`json:"detailsUrl"\``. `ghViewFields` adds `headRefOid,baseRefName` (statusCheckRollup already carries `detailsUrl`).
  - `check()` sets `HeadSHA` and `FailedRuns`: for each CheckRun counted as failing by `rollup`, parse `/actions/runs/(\d+)/` from `DetailsURL`.
  - `Rerun`: repo `owner/name` from the normalized PR URL path (`store.NormalizePRURL`, segments before `pull`); one `gh run rerun <id> --failed -R owner/name` per ID; return the first error after trying all.

- [x] **Step 4: Run** `go test ./internal/agent` — expect PASS.

- [x] **Step 5: Commit** `feat(agent): read head commit and failing runs, rerun failed jobs`

---

### Task 2: Store the head commit, reaction state and watch restarts

**Files:**
- Create: `internal/store/migrations/00016_pr_reactions.sql` (use the next free number on `main` at implementation time)
- Modify: `internal/model/model.go` (`PullRequest`, new `PRReaction`)
- Modify: `internal/store/prstatus.go`
- Test: `internal/store/prstatus_test.go`

**Interfaces:**
- Consumes: `model.PRCheck.HeadSHA` (Task 1).
- Produces:
  - Migration adds to `pull_requests`: `head_sha TEXT NOT NULL DEFAULT ''`, `rerun_sha TEXT NOT NULL DEFAULT ''`, `fix_requests INTEGER NOT NULL DEFAULT 0`, `resolve_requests INTEGER NOT NULL DEFAULT 0`, `resolve_requested_at TEXT`, `resolve_head TEXT NOT NULL DEFAULT ''`, `stale_conflict_reads INTEGER NOT NULL DEFAULT 0`, `hold_until TEXT`; to `agent_sessions`: `attention TEXT NOT NULL DEFAULT ''` (used by Task 3).
  - `model.PRReaction{RerunSHA string; FixRequests, ResolveRequests int; ResolveRequestedAt *time.Time; ResolveHead string; StaleConflictReads int; HoldUntil *time.Time}`.
  - `model.PullRequest` gains `HeadSHA string \`json:"-"\`` and `Reaction model.PRReaction \`json:"-"\`` (not in the API or exports).
  - `(*Store).RecordPullRequestCheck` also writes `head_sha`; merged/closed also clears `hold_until`.
  - `(*Store).SavePullRequestReaction(ctx, prID string, r model.PRReaction) error`.
  - `(*Store).ListWatchedPullRequests` returns rows with `watch_until > now OR hold_until > now`; `Watching` stays derived from `watch_until` only.
  - `(*Store).RestartPullRequestWatch(ctx, prID string) error`: `watch_until = now + PR watch minutes`; no-op when minutes is 0.
  - `(*Store).RestartSiblingPullRequestWatches(ctx, taskID, exceptPRID string) error`: same for every pull request in the task's project whose `state` is not `MERGED`/`CLOSED`, which belongs to a session of its task that is not finished (the `belongsTo` rule in SQL), except `exceptPRID`.
  - `(*Store).PullRequestOwner(ctx, prID string) (*model.AgentSession, bool, error)`: newest not-finished session of the PR's task that owns it (nil when none), and whether the task's status category is `done` or `canceled`.
  - `(*Store).AgentTurnEndedAfter(ctx, sessionID string, t time.Time) (bool, error)`: a `claude` event of type `result` or `result/*` with `created_at > t` exists.

- [x] **Step 1: Write the failing tests** in `prstatus_test.go`:
  - `TestRecordCheckStoresHead`: record a check with `HeadSHA: "h1"`, reload, `HeadSHA == "h1"`.
  - `TestSaveReactionRoundTrip`: save a `PRReaction` with every field set, reload via `GetPullRequest`, equal.
  - `TestHoldKeepsWatched`: `watch_until` in the past, `hold_until` in the future → listed with `Watching == false`; merged reading clears `hold_until`.
  - `TestRestartWatchNoopWhenOff`: PR watch minutes 0 → `RestartPullRequestWatch` leaves `watch_until` NULL.
  - `TestRestartSiblings`: project with task A (session S1, PR a1 open, PR a2 merged) and task B (session S2 finished, PR b1 open; session S3 live, PR b2 owned by branch) → `RestartSiblingPullRequestWatches(A, a1)` restarts only b2.
  - `TestPullRequestOwner`: owner by `agent_id`, by branch, none when the only owner is finished, `done` flag for a Done task.
  - `TestAgentTurnEndedAfter`: before/after a `result` event.

- [x] **Step 2: Run** `go test ./internal/store -run 'Record|Reaction|Hold|Restart|Owner|TurnEnded'` — expect FAIL.

- [x] **Step 3: Implement** the migration (with `-- +goose Down` dropping the columns), the model fields, and the store methods above. `prStatusCols` and `scanPullRequestStatus` read the new columns.

- [x] **Step 4: Run** `go test ./internal/store` and `go test ./internal/store -run Migrat` — expect PASS.

- [x] **Step 5: Commit** `feat(store): keep pull request reaction state and restart watches`

---

### Task 3: Attention mark on sessions, badge, and clearing by the owner

**Files:**
- Modify: `internal/model/agent.go` (`AgentSession`, `AgentAttention`)
- Modify: `internal/store/agent.go`, `internal/store/task.go` (`agentBadge`)
- Modify: `internal/server/api_agent.go` (messages and answers handlers)
- Modify: `internal/push/payload.go`, test `internal/push/payload_test.go`
- Modify: `web/openapi.json`, `web/src/api/schema.d.ts` (via `make openapi`)
- Test: `internal/store/agent_test.go`, `internal/server/api_agent_test.go`

**Interfaces:**
- Consumes: `agent_sessions.attention` column (Task 2).
- Produces:
  - `model.AgentSession.Attention string \`json:"attention" doc:"Why fuda stopped reacting and waits for the owner: CI failing or Conflict; empty otherwise"\``.
  - `model.AgentAttention` gains `Reason string \`json:"reason" doc:"Why fuda waits for the owner; empty otherwise"\`` (the session's attention).
  - Constants in `model`: `AttentionCIFailing = "CI failing"`, `AttentionConflict = "Conflict"`.
  - `(*Store).SetAgentAttention(ctx, sessionID, reason, comment string) error`: sets the column and adds `comment` to the session's task as actor `fuda`, in one transaction; no-op (no second comment) when already set.
  - `(*Store).ClearAgentAttention(ctx, sessionID string) error`: clears the column and resets `fix_requests`, `resolve_requests`, `resolve_requested_at`, `resolve_head`, `stale_conflict_reads`, `hold_until` of the pull requests the session owns.
  - `agentBadge`: `failed` stays `failed`; otherwise `attention <> ''` gives `needs_you`; otherwise as today.
  - `SetAgentAttention` and `ClearAgentAttention` follow the Web Push pattern of `UpdateAgentSession` (`attentionOf` before and after, `pushDue`, `notifyAgent` after commit), so marking an idle session pushes once.
  - `push.NewPayload` uses `a.Reason` as the label for `needs_you` when non-empty (`CI failing: FUDA-1`).

- [x] **Step 1: Write the failing tests**
  - store `TestSetAttentionNotifies`: with a notifier registered, marking an idle session calls it once with `Badge == "needs_you"`, `Reason == "CI failing"`.
  - push `TestPayloadUsesReason` in `internal/push/payload_test.go`.
  - store `TestAttentionMakesNeedsYou`: idle session, `SetAgentAttention(..., AttentionCIFailing, "...")` → task `agent_state == "needs_you"`, `AgentAttention` item has `Reason == "CI failing"`, one comment by `fuda`; calling again adds no comment.
  - store `TestBadgeFailedWinsOverAttention`.
  - store `TestClearAttentionResetsCounters`: owned PR with counters set → all reset; a PR not owned keeps its counters.
  - server `TestSendClearsAttentionOnlyFromAPI`: POST `/messages` clears the mark; `Manager.Send` called directly does not.
  - server: POST `/answers` clears the mark.

- [x] **Step 2: Run** `go test ./internal/store ./internal/server -run 'Attention|Badge'` — expect FAIL.

- [x] **Step 3: Implement.** The handlers call `ClearAgentAttention` before `m.Send` / `m.Answer`. Run `make openapi`.

- [x] **Step 4: Run** `go test ./internal/store ./internal/server` and `make openapi-check` — expect PASS.

- [x] **Step 5: Commit** `feat(agent): mark sessions that wait for the owner after fuda gives up`

---

### Task 4: The reaction decision as a pure function

**Files:**
- Create: `internal/prwatch/decide.go`
- Test: `internal/prwatch/decide_test.go`

**Interfaces:**
- Consumes: `model.PRCheck` (Task 1), `model.PRReaction` (Task 2), `model.AttentionCIFailing/AttentionConflict` (Task 3).
- Produces:

```go
type Action int

const (
	ActRerun Action = iota + 1
	ActRequestFix
	ActReportPassed
	ActRequestResolve
	ActAttentionCI
	ActAttentionConflict
)

type Input struct {
	Prev      *model.PRCheck // nil: first reading
	Cur       model.PRCheck
	Reaction  model.PRReaction
	TurnEnded bool // the session holds a turn result after Reaction.ResolveRequestedAt
}

// Decide returns the actions for one new reading and the reaction state to
// store after them (before the actions' own bookkeeping, done by the caller).
func Decide(in Input) (acts []Action, next model.PRReaction)
```

Rules (spec 3.1, 4.1–4.3). Only for `Cur.State == OPEN && !Cur.IsDraft`; otherwise no actions and `next == in.Reaction`. `fresh := Prev == nil || Prev.IsDraft`.

CI, `ciChanged := fresh || Prev.Checks != Cur.Checks || Prev.HeadSHA != Cur.HeadSHA`:
- `ciChanged && failing`: `RerunSHA != HeadSHA && len(FailedRuns) > 0` → `ActRerun`, `next.RerunSHA = HeadSHA`; else `FixRequests < 2` → `ActRequestFix`, `FixRequests++`; else `ActAttentionCI`.
- `ciChanged && passing && !fresh && Prev.Checks in {pending, failing}` → `ActReportPassed`, `FixRequests = 0`.

Conflict:
- `Cur.Mergeable == MERGEABLE` → clear `ResolveRequests`, `ResolveRequestedAt`, `ResolveHead`, `StaleConflictReads`.
- `UNKNOWN` → nothing changes.
- `CONFLICTING` with `ResolveRequestedAt == nil` → `ResolveRequests < 2` ? `ActRequestResolve` (`ResolveRequests++`, `ResolveHead = HeadSHA`; the caller sets `ResolveRequestedAt`) : `ActAttentionConflict`.
- `CONFLICTING` with a request outstanding and (`TurnEnded` or `HeadSHA != ResolveHead`) → `StaleConflictReads++`; at 2: head unchanged → `ActAttentionConflict`; head changed → `ResolveRequests < 2` ? `ActRequestResolve` (reset `StaleConflictReads`, new `ResolveHead`) : `ActAttentionConflict`.
- `CONFLICTING` with a request outstanding, turn not ended, head unchanged → nothing.

- [x] **Step 1: Write the failing table test** `TestDecide` with at least these rows (name: prev → cur, reaction → actions):
  - first reading conflicting → RequestResolve
  - first reading failing with runs → Rerun
  - first reading passing → none
  - pending → passing → ReportPassed, FixRequests reset
  - failing → failing same head after rerun stored as pending: prev pending → failing, RerunSHA == head → RequestFix
  - failing, no Actions runs → RequestFix
  - failing after FixRequests 2, new head not rerun yet → Rerun; same head rerun done → AttentionCI
  - draft → ready while conflicting → RequestResolve
  - conflicting, requested, turn not ended → none
  - conflicting, requested, turn ended, first stale read → none, StaleConflictReads 1; second → AttentionConflict
  - conflicting, requested, head changed, two reads → RequestResolve (ResolveRequests 2); again → AttentionConflict
  - closed / merged / draft → none
  - `TestDecideUnknownKeepsConflictRecord`: conflicting requested → unknown → conflicting does not send again.
- [x] **Step 2: Run** `go test ./internal/prwatch -run TestDecide` — expect FAIL.
- [x] **Step 3: Implement** `Decide`.
- [x] **Step 4: Run** `go test ./internal/prwatch` — expect PASS.
- [x] **Step 5: Commit** `feat(prwatch): decide reactions to pull request readings`

---

### Task 5: Execute reactions in the watcher and restart sibling watches after merges

**Files:**
- Create: `internal/prwatch/react.go`, `internal/prwatch/messages.go`
- Modify: `internal/prwatch/watcher.go`, `internal/agent/manager.go` (`Finish`), `internal/cli/server.go`
- Test: `internal/prwatch/react_test.go`, `internal/agent/finish_test.go`

**Interfaces:**
- Consumes: everything above; `agent.Manager.Send(ctx, sessionID, text string) error`.
- Produces:
  - `prwatch.Sender` interface: `Send(ctx context.Context, sessionID, text string) error`.
  - `func (w *Watcher) EnableReactions(s Sender, r agent.PRRerunner)`; without it the watcher only records, as today.
  - Messages in `messages.go`, each naming the PR URL and starting with `fuda:`:
    - fix: `fuda: CI is failing on <url> (a rerun of the failed jobs failed too). Look at gh pr checks and the failing logs, fix the cause, commit and push.`
    - passed: `fuda: CI passed on <url>. No action is needed unless something is left to do.`
    - resolve: `fuda: <url> conflicts with its base branch. Fetch and merge origin/<base> (do not rebase), resolve the conflicts, run the tests, commit and push.` (`<base>` is `PRCheck.BaseRef`)
    - attention comments: `fuda stopped asking the agent to fix CI on <url> after <n> attempts.` / `fuda stopped asking the agent to resolve the conflict on <url>.`

`check()` after a successful `RecordPullRequestCheck`, when reactions are enabled:
1. Previous merged-state transition: `Cur.State == MERGED` and previous state was not → `RestartSiblingPullRequestWatches(pr.TaskID, pr.ID)`.
2. `PullRequestOwner`; skip when nil, task done, or `owner.Attention != ""`.
3. `TurnEnded` via `AgentTurnEndedAfter` only when `ResolveRequestedAt != nil`.
4. `Decide`; then per action: `ActRerun` → `Rerun`, on success store the reading's checks as `pending`; on error fall through to `ActRequestFix` logic (count it); `ActRequestFix`/`ActRequestResolve` → `Send`, set `HoldUntil = now + 24h`, `RestartPullRequestWatch`, and for resolve `ResolveRequestedAt = now`; `ActReportPassed` → `Send`; `ActAttention*` → `SetAgentAttention`, clear `HoldUntil`.
5. Clear `HoldUntil` when the reading is settled (`checks` in {passing, none} and `MERGEABLE`).
6. `SavePullRequestReaction`. Errors are logged, never returned (gh may be down).

`Manager.Finish`: after the merges, for each merged URL call `RestartSiblingPullRequestWatches(d.ID, <that PR's ID>)`; errors logged.

`cli/server.go`: `watcher.EnableReactions(agentMgr, gh)` only when `!cfg.Agent.Stub && agentMgr != nil`.

- [x] **Step 1: Write the failing tests** in `react_test.go` (fake checker, fake sender recording `(sessionID, text)`, fake rerunner; store from `openStore`, session created with `CreateAgentSession`, PR linked with its `AgentID`):
  - `TestReactFailingRerunsThenRequestsFix`: failing → rerun called once, no message, stored checks `pending`; next failing → one fix message containing the URL.
  - `TestReactPassingReports`: pending → passing → one message with "CI passed".
  - `TestReactConflictResolvesAndEscalates`: conflicting → resolve message, `hold_until` set; add a `result` event; two conflicting ticks → session attention `Conflict`, one comment, no further message.
  - `TestReactSkipsFinishedSessionAndDoneTask`.
  - `TestReactMergedRestartsSiblings`: PR A goes merged → sibling B's `watch_until` restarted.
  - `TestNoReactionsWhenDisabled`: without `EnableReactions`, failing reading sends nothing (existing tests keep passing).
  - `finish_test.go` `TestFinishRestartsSiblingWatches`.
- [x] **Step 2: Run** `go test ./internal/prwatch ./internal/agent -run 'React|NoReactions|FinishRestarts'` — expect FAIL.
- [x] **Step 3: Implement.**
- [x] **Step 4: Run** `go test -race ./internal/prwatch ./internal/agent ./internal/cli` — expect PASS.
- [x] **Step 5: Commit** `feat(prwatch): react to CI results and conflicts of agent pull requests`

---

### Task 6: Web: show why fuda waits; docs

Every turn end already notifies: Web Push (`internal/push`, `pushDue` in `internal/store/agent.go`) sees each badge change on the server, so the short-turn gap of spec 4.4 does not exist on `main` and needs no web change.

**Files:**
- Modify: `web/src/features/agent/stateLabel.ts` and its callers
- Modify: `README.md` (pull request status section), `AGENTS.md` (status list)
- Test: `web/src/features/agent/stateLabel.test.ts` (create if missing)

**Interfaces:**
- Consumes: `AgentSession.attention` (Task 3).

- [x] **Step 1: Write the failing test** `stateLabel`: a session with `attention: "Conflict"` in `idle` → `Conflict`; `failed` stays `Failed`; empty attention unchanged.
- [x] **Step 2: Run** `pnpm --dir web test -- stateLabel` — expect FAIL.
- [x] **Step 3: Implement** `stateLabel(state, question, attention)`: returns `attention` when non-empty and state is not `failed`/`finished`. Update callers.
- [x] **Step 4: Run** `make ci` — expect all green; quote the result.
- [x] **Step 5: Docs.** README: one paragraph under pull request status describing reruns, fix/resolve requests, the cap of 2 and the Needs you reasons. AGENTS.md status: one sentence pointing at this spec and plan.
- [x] **Step 6: Commit** `feat(web): show why fuda waits for the owner`
