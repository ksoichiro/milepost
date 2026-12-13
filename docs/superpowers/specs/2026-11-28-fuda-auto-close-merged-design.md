# fuda: close tasks whose work an agent merged itself

Status: draft, 2026-11-28. Builds on `2026-11-23-fuda-gated-auto-merge-design.md`
(the finish job, the verification line, `model.ClassifyChange`) and
`2026-11-02-fuda-agent-merge-only-design.md` (Merge without finishing). This is
a design only. The implementation is split into tasks (section 9).

## 1. Goal

When an agent merges its own work (`gh pr merge` for `pr`, `git merge --no-ff`
for `local-merge`), the task stays In Progress until the owner presses Merge and
finish. The gated auto-merge does not help: it only evaluates open candidates,
and a task with none ends as "nothing to merge" (`autoMerge` in
`internal/agent/automerge_run.go`). Recent examples are the tasks behind #431,
#433, #434 and #436.

The goal is to move such a task to Done by itself when nothing is left that only
the owner can check, and to leave it open, with the reason visible, when
something is.

Closing is not merging. It never touches git or GitHub, so it is safe to run
more often than auto-merge and needs no checks of its own.

## 2. Decisions

- Per project, off by default, in a new setting `auto_close_merged` that sits
  next to `auto_merge` and is independent of it (section 7). Option B (reuse
  `auto_merge`) was rejected: the two answer different questions, "may fuda
  merge" and "may fuda close what is already merged", and some projects want
  only one of them.
- "No real-device check needed" is read from two signals together (section 4):
  the verification line of the merged head, and the change kind. Labels were
  rejected: they add a manual step for the owner.
- Trigger: the existing auto-merge evaluation (session end and the 5 minute
  sweep), plus the pull request watcher's first MERGED reading (section 5).
  Watcher only and session end only were rejected: each misses a case.
- Waiting for `make deploy` is not a close condition (section 6).
- The close is the finish job of "Finish without merging" (nothing to merge, no
  status), run with its own actor `fuda-auto-close`, followed by one record
  comment. It reuses the existing code, so worktree removal and session cleanup
  stay in one place.

## 3. Target

A task qualifies for evaluation when all of these hold:

1. **Enabled.** The project's `auto_close_merged` is on.
2. **Task state.** `autoMergeTaskReason` is empty: the task is not done,
   canceled or waiting, every unfinished session is `stopped`, none has an
   `attention` mark, and at least one session ended. This is the same function
   auto-merge uses, so a session that asked the owner something keeps its task
   open.
3. **Something was merged.** The task has at least one finish candidate that is
   merged (below) and none that is still open. A task with an open candidate is
   left to the auto-merge evaluation or to the owner, whatever the setting.
4. **Every merged candidate qualifies** under section 4. One that does not keeps
   the whole task open, like the finish that merges all candidates or none.

Merged is read per integration, with the readers that Merge and finish already
uses:

| Integration | Merged means | Head for the verification line |
| --- | --- | --- |
| `pr` | GitHub says `MERGED` (`m.github().View`, as `isMergedSessionPR`). The watcher's stored state is not trusted alone, because it lags. | The pull request's head commit. |
| `local-merge` | `branchIsMerged` on the recorded branch (stage `merged` or `pushed`). | `Merge.Tip`, the tip that was merged. |

A pull request the owner or someone else created is not a session candidate
(`belongsTo`) and is not looked at.

## 4. Telling "needs the owner" from "does not"

For each merged candidate the evaluation reads two things.

**Verification result.** The same `verdictFor` as gate 8, called with the merged
head: the newest `Verification: pass|fail|skip <sha>` line in a comment by the
task's own agent whose SHA equals that head (case-insensitive). The rules for
who may write it and the exact SHA match stay as they are, so a result is never
reused for another head. The skill writes `skip` whenever a real-device aspect
is involved (the installed PWA on a real phone, Web Push, IME input, a real
claude or codex, a real GitHub account, production data), so `skip` is how an
agent says "the owner still has to look".

**Change kind.** `model.ClassifyChange` over the changed files. The files are
read from `gh pr diff --name-only` for `pr` (it works for a merged pull request)
and from `git diff --name-only <merge commit>^1 <merge commit>` for
`local-merge`, the same place `describeCandidate` reads them from before a merge.
`model.MatchInstructionPaths` is applied to the same list.

The rule, evaluated in this order. The first match decides.

| # | Condition | Result |
| --- | --- | --- |
| 1 | Verification is `fail` | Keep. The merged work is known to be broken. |
| 2 | Verification is `skip` | Keep. The agent asked for a real-device check. |
| 3 | Any file matches an instruction path | Keep. The owner confirmed the merge, but what agents are told changed, so the owner closes it. This mirrors gate 3. |
| 4 | Verification is `pass` | Close. |
| 5 | Change kind is documentation only or tests only | Close, with no verification line needed. The same basis as stage 1 of auto-merge. |
| 6 | Anything else (no line, code change) | Keep. What is unknown is not let through. |

Notes:

- The comparison uses the head at merge time. For `pr` that is the `headRefOid`
  that `gh pr view` returns while the evaluation runs, not the watcher's stored
  `HeadSHA`, which may be older than the final push. A line written for an
  earlier head then fails to match and the task is kept, which is the safe
  direction.
- Rows 1 and 2 outrank 5: an agent that wrote `skip` on a documentation change
  meant it.
- A candidate whose files or head cannot be read counts as row 6.
- Size limits do not apply: nothing is merged here.

## 5. Trigger and relation to auto-merge

Two triggers, one evaluation:

- **Session end and the 5 minute sweep.** `AutoMergeTasks` today lists tasks
  with a stopped task session in a project whose `auto_merge` is not `off`. It
  lists them when `auto_merge` is not `off` **or** `auto_close_merged` is on.
  `local-merge` has no watcher, so the sweep is its only trigger and a merge by
  the agent is noticed within `AutoMergeSweepInterval`.
- **The watcher's first MERGED reading.** `Watcher.react` already notices
  "newly MERGED" (`internal/prwatch/react.go`). It also asks the agent manager to
  evaluate the pull request's task, through a narrow callback in the style of
  `PRRerunner`, so a `pr` merge does not wait for the next sweep. The callback
  only starts the same `goAutoMerge`, which takes the per-task lock and skips a
  second concurrent run. A session still running at that moment is skipped by
  gate 2, and the session-end trigger picks the task up.

The evaluation is `AutoMergeTask` with two changes:

- Gate 1 of auto-merge ("auto-merge is off") no longer ends the evaluation when
  `auto_close_merged` is on. Auto-merge steps are skipped and only the close
  evaluation runs.
- Where `autoMerge` returns "nothing to merge", it runs the close evaluation
  instead (when enabled). A task with open candidates never reaches it.

The two share the lock (`am.take`) and the `needs_you` plumbing, so a close and
an auto-merge of one task can never run at once. They use different actors
(`fuda-auto-merge` merges, `fuda-auto-close` closes), so the activity and any
later sampling view tell them apart.

The result type gains an outcome `AutoMergeClosed`, and a kept task reports
`AutoMergeSkipped` with the reason (section 8). A task is not marked
`needs_you`: keeping a task open for a real-device check is the normal flow, not
a failure.

## 6. Production deploy is not a condition

`make deploy` stays manual and fuda has no way to know it finished
(`2026-11-23-fuda-gated-auto-merge-design.md`, section 7). Done after the merge
does not hide the pending deploy: a merged but unpushed branch shows in the
Branches graph. An owner who wants the task to stay open until the deploy has the
project setting off, or the agent can write `Verification: skip` with the deploy
as the thing to check. Option B (wait for the deploy) would need a push or deploy
signal that does not exist and is not built here.

## 7. Setting, API and screen

- A column `projects.auto_close_merged` (boolean, default false), migration
  `00061_project_auto_close_merged.sql` (renumber on merge if taken).
- `Project`, `CreateProjectInput` and `UpdateProjectInput` get
  `auto_close_merged` (`bool`, and a `*bool` in the update input like the other
  optional fields). The OpenAPI file `web/openapi.json` is regenerated.
- The project settings screen gets a checkbox "Close tasks whose work the agent
  merged itself" next to the auto-merge selector, with a one line help text that
  names the rule: closed only when the verification says pass, or when the change
  is documentation or tests only.
- The `fuda project` CLI and the MCP project tools show and set the field where
  they already do so for `auto_merge`.
- Exports and snapshots include the field like the other project settings.

## 8. Record and showing why a task stayed open

**Closed.** One task comment by `fuda-auto-close`, written after the finish job,
which already writes its own comment and status change under the same actor:

```
Closed automatically: the agent merged its work itself and nothing is left for
the owner to check.
- <pull request URL or branch>: merged at <merge commit or head>, <kind>,
  verification `<line>` (or "no verification line, documentation only")
```

**Kept.** No comment, because this is the common case and a comment on every
sweep would be noise. The reason is shown where the owner already looks for
candidates: the Agent tab's finish area lists each merged candidate with the
same reason text style as the auto-merge candidates, for example
`Not closed automatically: verification skipped (`Verification: skip 3d0ed1f`),
the owner checks it` or `... no verification result for the merged head`. The
server computes it in the finish candidate reading next to `AutoMergeEval`, so
the web UI needs only a new line, not new logic. When the evaluation moves from
keep to close or the other way, nothing else changes.

A merged candidate is listed there only while the task is not done.

## 9. Not covered, and implementation tasks

Not covered: closing a task whose work the owner merged by hand, closing on a
push or deploy signal, closing tasks without any recorded branch or pull
request, and a revert of the close (the owner moves the task back by hand, as
for any status).

Implementation tasks, in order (each its own fuda task):

1. Setting: column, model, store, API, OpenAPI, CLI and MCP, settings screen,
   export. The evaluation does not use it yet.
2. Evaluation: the merged readers for both integrations, section 4 as a pure
   function with a table test, the kept-reason text in the finish candidates.
   Dry run, visible to the owner, no close yet.
3. Close: the `AutoMergeTasks` change, the evaluation wired into
   `AutoMergeTask`, the finish job with actor `fuda-auto-close`, the record
   comment, the `AutoMergeClosed` outcome.
4. Watcher trigger: the callback from `Watcher.react`, with a test that a first
   MERGED reading starts one evaluation and a repeated one does not.
5. Docs: the Web UI guide (`docs/web-ui.md`) and the agent-facing usage text
   that describes the finish flow.
