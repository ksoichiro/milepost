# fuda: gated auto-merge of agent work

Status: draft, 2026-11-23. Builds on `2026-11-06-fuda-branch-tracking-design.md`
(local-merge), `2026-11-08-fuda-merge-method-design.md` and
`2026-11-18-fuda-instruction-merge-guard-design.md`. This is a design only.
The implementation is split into tasks (section 9).

## 1. Goal

A branch or pull request an agent produced reaches `main` without a click when
every gate in section 3 holds. The owner stops confirming each small, safe
change in the morning and looks at what was merged afterwards (the sampling
view is a separate design).

Auto-merge is only as safe as its checks, and it suits changes that are easy to
undo. So it starts with the changes whose risk is set by their kind alone
(documentation, tests) and widens to code only once the verification skill
exists and its result can be read (section 5).

## 2. Decisions

- Per project, off by default. The setting sits next to `refine_auto_apply` in
  the project settings and also picks the scope (section 5).
- Stage 1 covers documentation-only and test-only changes (option A). Stage 2
  adds code changes that carry a passing verification result. Code changes are
  not in stage 1 (option B was rejected).
- Both integrations are covered: `local-merge` (`git merge --no-ff`) and `pr`
  (`gh pr merge`, with the project's merge method). Auto-merge calls the same
  code as "Merge and finish", so every existing check still runs.
- Auto-merge ends at `main`. It never pushes and never runs `make deploy`, which
  stay manual (decided, see section 7).
- fuda runs the checks itself instead of trusting the agent's report
  (section 4).
- The instruction-file guard is not relaxed. A branch that touches an
  instruction path is never auto-merged, and `confirm_instruction_changes` is
  never sent by fuda.

## 3. Gates

All of these must hold, evaluated in this order. The first failure decides the
outcome (section 6).

1. **Enabled.** The project's `auto_merge` is not `off`.
2. **Scope.** The changed files (`git diff --name-only <main>...<branch>`, or
   `gh pr diff --name-only`) fit the project's stage (section 5). A file that
   cannot be classified counts as code.
3. **No instruction files.** `model.MatchInstructionPaths` over the same file
   list is empty. This reuses the guard as it is.
4. **Order.** `unmergedPrerequisite` is empty: every `blocked_by` task's branch
   is merged.
5. **Mergeable.** The existing candidate check passes (`local-merge`: main
   checkout on main, clean, no merge in progress, branch exists. `pr`: the pull
   request is open and mergeable).
6. **Size.** Changed files and changed lines (added plus deleted, from
   `git diff --numstat`) are within the stage's limits. The starting values are
   constants in the server, to be tuned once real data exists:

   | Stage | Files | Lines |
   | --- | --- | --- |
   | 1 (docs and tests) | 20 | 500 |
   | 2 (code) | 15 | 300 |

7. **Checks passed** (section 4), for the current branch tip.
8. **Verification passed** (stage 2 only, section 5), for the current branch
   tip.

9. **Author** (`pr` only, added later, section 3.1). The pull request was
   created by the account that gh is signed in as, the owner. It is numbered 9
   so that the numbers above stay as they were, but it is evaluated right after
   gate 1.

Gates 1 to 6 are cheap and read git only (gate 9 reads the `gh pr view` result that gate 5 needs anyway). Gates 7 and 8 are the expensive ones
and run last, so a change that fails early costs nothing.

### 3.1 Author gate

A pull request from anyone but the owner is never auto-merged, even when every
other gate holds. Merging a change nobody on the team wrote, without a person
reading it, is how malicious code or a poisoned dependency gets in.

- "The owner" is the login that gh is authenticated as on the machine that runs
  fuda (`gh api user`). Every other author is external: a fork contributor, a
  collaborator, and a bot such as Dependabot, whose dependency updates carry the
  most supply-chain risk. Comparing against the repository's fork status
  (`isCrossRepository`) was rejected, because it lets those bots through.
- The author comes from `gh pr view --json author`. A pull request whose author
  or owner cannot be read does not pass: what is unknown is not let through,
  like the other gates.
- The gate is evaluated after gate 1 and before gate 2, since it needs only the
  `gh pr view` result that gate 5 reads anyway. A failure is out of scope
  (section 6): the candidate stays for the owner's click, with `Author: <login>
  is not the owner` as its reason. There is no attention mark and no comment,
  because an owner reviewing someone else's pull request is the normal flow.
- `local-merge` has no gate 9: its branches are made on the owner's machine.
- `fuda agent guard` applies the same rule to `gh pr merge` run by an agent: it
  denies the merge of a pull request the owner did not create and tells the agent
  to ask the owner. The owner's escape hatch is `FUDA_ALLOW_EXTERNAL_PR=1` in
  front of the command, the counterpart of `FUDA_ALLOW_INSTRUCTION_CHANGES`.
  A guard that cannot read the author lets the merge through, like the
  instruction check, so a broken gh does not block all work.
- The auto-merge record comment (section 8) names the pull request's author.

## 4. Where the check results come from

Options for `make ci` and `make web-e2e`:

- **A. The agent reports.** The agent comments that it ran them. Cheap, but the
  gate then trusts the thing it is meant to restrain. A stale or untrue report
  passes.
- **B. fuda runs them (chosen).** After gates 1 to 6 hold, fuda creates a
  throwaway detached worktree from `main`, merges the branch into it, runs the
  project's `auto_merge_check_command`, and records the result against the
  branch tip SHA. The check therefore covers the merge result, not just the
  branch, which is what the merge will produce.
- **C. Both.** Not worth the complexity.

Details for B:

- `auto_merge_check_command` is a project setting (empty means auto-merge cannot
  pass gate 7, except for documentation-only changes below). For this
  repository it is `make ci && make web-e2e`. fuda runs it with the repository's
  existing test-load guard, so it waits behind other runs instead of piling on.
- A documentation-only change (every file under `docs/`, a root `*.md`, or
  `deploy/README.md`, the definition in `AGENTS.md`) skips the command, as
  humans do today. This list is the same one as `paths-ignore` in the CI
  workflow and moves to a single shared helper so the three places cannot
  drift.
- The result is stored on the branch record (tip SHA, command, exit status,
  finished at, log tail). A new tip invalidates it. Results are not reused
  across tips.
- A run has a timeout (30 minutes) and at most one runs per project at a time.
  Timeout and failure both count as "checks failed".
- The worktree is removed afterwards, success or not.

As built (implementation task 3):

- `agent.MergeCheck` does the run and `Manager.RunAutoMergeCheck` is the entry
  point for task 4. The worktrees go to `.checks/` under the worktree root.
  The throwaway merge commit is made with signing and hooks off, because
  nothing keeps it and a passphrase prompt would hold the check until the
  timeout.
- `local-merge` checks the local branch against the local main branch. `pr`
  fetches origin first and checks origin's copy of the branch against origin's
  main branch, falling back to the local refs.
- The 30 minutes include the time the command waits in the test-load guard
  (up to 10 minutes), so the tests keep at least 20.
- A second check of the same project waits for the first (a per-project slot,
  given up when the caller's context ends). It does not take the repository
  lock of `Merge`, since the main checkout is not touched.
- The result is stored on `task_branches` (`check_*` columns) and shown as
  `check` on the branch in the API: tip SHA, `outcome` (`passed`, `skipped`
  for documentation-only, `failed`), a one-line `reason`, command, exit status
  (-1 when the command did not run to the end), the last 4 KB of output and
  the finish time. `stale` is computed on read: it is set when the branch tip
  differs from the SHA the check ran for, or when the tip is unknown.
  `BranchCheck.Passed()` is what gate 7 reads. Results are not exported.
- An empty command fails the check, except for a documentation-only change.
  A merge conflict also fails it, without running the command.

### Check source: fuda's command or GitHub CI

Added later (a `pr` project that already runs GitHub Actions ran the same
checks twice, and with an empty command no code change could pass gate 7).
The project setting `auto_merge_check_source` picks where gate 7 gets its
evidence:

- `command` (default): everything above. Existing projects keep it, so nothing
  changes until the owner picks the other value. An empty command still fails
  gate 7 for anything but a documentation-only change.
- `github_ci`: the pull request's own CI result. Only a project whose
  `integration` is `pr` can have it. The API refuses it for `local-merge`, and
  refuses switching a `github_ci` project to `local-merge`. The settings page
  shows the option disabled with the reason. `auto_merge_check_command` is kept
  but not used.

The `github_ci` rules, which read the same `statusCheckRollup` as gate 5 (every
job counts, `SUCCESS`, `NEUTRAL` and `SKIPPED` are success, no distinction
between required and optional jobs, so both gates explain themselves the same
way). An old attempt that a rerun replaced is not an entry: the newest attempt
of each named check stands for it, as in the pull request status design:

- Passed: the rollup of the pull request's head commit is not empty and has no
  failing or pending entry. The result is stored on the branch record for that
  head SHA, like any check.
- A documentation-only change is `skipped` as before: the CI workflow's
  `paths-ignore` is the same list, so no CI run is normal for it.
- Rollup empty (CI did not run for this head): gate 7 stops with `Checks: GitHub
  CI has not run for this head yet`. Gate 5 does not stop it, because it treats
  an empty rollup as mergeable. Running (`GitHub CI is still running`) stops the
  same way. Both are waiting states, not failures: nothing is stored, the
  session is not marked for the owner, and the next sweep looks again.
- Failing: gate 5 already stops with `Mergeable: Checks are failing`, and gate 7
  repeats it with `Checks: GitHub CI is failing` if a result slips in between.
- The head moving: the result belongs to its head SHA and is never reused for
  another. The merge is `gh pr merge --match-head-commit <evaluated head>`, so
  a push after the evaluation makes the merge fail instead of merging
  unchecked work.
- The record: `check` on the branch has the head SHA, `passed`/`skipped`/
  `failed`, and a reason that starts with `GitHub CI`. `command` is empty and
  the exit status is 0 for passed or skipped, -1 for failed. The auto-merge
  comment names the check by that reason.
- Nothing runs on this machine, so the per-project slot, the worktree and the
  timeout of the `command` source do not apply.

## 5. Scope and stages

`auto_merge` takes one of `off`, `docs_tests` and `code`.

| Value | Auto-merges | Needs |
| --- | --- | --- |
| `off` (default) | nothing | |
| `docs_tests` | documentation-only or test-only changes | gates 1 to 7 |
| `code` | the above, plus code changes | gates 1 to 8 |

Classification, per changed file:

- Documentation: the `AGENTS.md` definition above.
- Test: `*_test.go`, `*.test.ts`, `*.test.tsx`, `web/e2e/**`, and `testdata/`
  directories. A change is test-only when every file is a test file. A mix of
  tests and documentation counts as `docs_tests`. Anything else is code, so a
  change that touches one production file and one test is code.
- Instruction paths are handled by gate 3 before any of this.

Stage 2 and the verification skill. The verification skill (a separate task)
makes the agent start a throwaway fuda, operate the change and comment the
result. Auto-merge reads that result, so the skill's output needs a fixed shape.
This design asks the skill for one line in a task comment:

```
Verification: pass <tip sha>
```

(`fail` and `skip` are the other values). fuda accepts a result only when the
SHA equals the branch tip and the comment actor is the session's agent. Stage 2
is not implemented until the skill exists and emits this line. If the skill
design needs another shape, this section changes, not the skill's usefulness.

As built (implementation task 5):

- The verify-change skill writes the line at the top of its comment. It writes
  `skip` when any item of its "What an agent cannot verify" list touches the
  change, so a change that needs the owner's eyes is never auto-merged.
- "The session's agent" is the actor its backend writes with
  (`model.RefineActorFor`: `claude-code` or `codex`). `AgentSession.Actor` is
  who started the session (the owner or `fuda-auto-start`), so it cannot be used.
  A comment by the owner or by fuda never counts. The actor is the name a
  writer claims (`X-Milepost-Actor`), not an authenticated identity, so this stops
  accidents and the owner's own comments, not a client that lies.
- The line must be alone on its line, with the full branch tip (the local tip
  for `local-merge`, the head GitHub reports for `pr`). Of the matching lines the
  one in the newest comment wins, so a later `fail` overrides an earlier `pass`.
- Gate 8 applies to code changes only. Documentation and test changes under
  `code` still need gates 1 to 7 and the stage 1 limits. Code changes use the
  stage 2 limits (15 files, 300 lines).
- Gate 8 is read before the checks run: a code change without a passing result
  stops there, so no check is run for it. `pass` goes on to gate 7.
- No line for the tip, or `skip`: out of scope, the candidate stays for the
  owner's click with `Verification: ...` as its reason. `fail`: nothing is
  merged, the session gets the attention `Auto-merge verification failed` and a
  comment.
- The record comment says stage 2, gates 1-8 and repeats the verification line.

## 6. Outcomes and failure handling

Evaluation runs when an agent session for the task ends with a recorded branch,
and again on a periodic sweep for candidates that were deferred.

- **Out of scope** (gates 1, 2, 3, 4, 6, 9, and 8 when the result is simply absent): the
  normal flow continues. The candidate stays for the owner's click, with the
  reason shown. No alarm, because this is the common case.
- **Waiting on the environment** (gate 5: main checkout dirty or busy): deferred
  and retried by the sweep. After 1 hour the reason is surfaced as a task
  comment once.
- **Checks failed, verification failed, or the merge itself failed**: nothing is
  merged and the session is marked `needs_you` with the unmet gate as the
  reason, shown in the candidate reason. The owner decides.
- A merge that failed halfway is aborted by the existing `GitMerger.Merge`, so
  main is left as it was.

Evaluation takes the same per-repository lock as `Merge`, and re-reads the
branch tip inside it. A tip that moved since gate 7 means the result is stale
and the evaluation restarts.

As built (implementation task 4):

- `Manager.AutoMergeTask` evaluates one task. It runs when a host exits and
  leaves its session `stopped` (an owner's Stop; a `failed` session is not
  evaluated, and neither is one stopped by the idle timeout, which only frees
  resources while the owner has not answered and says nothing about the work
  being finished), and on a sweep every 5 minutes
  (`AutoMergeSweepInterval`, `Manager.RunAutoMerger`) over the tasks with a
  stopped task session in a project whose `auto_merge` is not `off`. One task
  is evaluated at a time; a second trigger for it is skipped.
- A task is left to the owner, with no comment, when it is waiting, done or
  canceled, when any of its unfinished sessions is not stopped, or when one is
  marked for the owner (`attention`). A finish merges every open candidate, so
  every candidate must pass. One out of scope leaves all of them.
- Gate 7 is part of the candidate evaluation: `Gates 1-6 pass (checks not run
  yet)` when no check ran for the current tip, `All gates pass` when one passed
  or was skipped, and `Checks: <reason>` when it failed. A pull request's check
  is matched to the head GitHub reports, a branch's to the local tip. When gates
  1 to 6 pass and no check ran, the evaluation runs `RunAutoMergeCheck` and
  starts over, at most twice.
- The merge is the finish job of Merge and finish, with actor
  `fuda-auto-merge` and no status, so the task moves to the first Done status
  and its worktrees are removed. The tips the checks ran on travel with the
  request: `GitMerger.MergeTip` compares the branch inside the repository lock,
  and a pull request is merged with `gh pr merge --match-head-commit`. A tip
  that moved between the evaluation and the merge fails the merge.
- Waiting on the main checkout: `Main checkout has uncommitted changes`, `has a
  merge in progress` and `is not on <main>`. The wait and its one notice live
  in memory, so a server restart starts the hour again. Other gate 5 reasons of
  a pull request (checks pending, not mergeable) count as out of scope, and the
  next sweep looks again.
- Needs you: attention `Auto-merge checks failed` with a comment naming the
  branch, tip, reason, command and exit status, or `Auto-merge failed` after the
  finish job wrote its usual `Finish failed: ...` comment. The candidate shows
  `Checks: ...` or `Mergeable: auto-merge failed: <job error>`. The mark clears
  as for the other attention reasons, when the owner writes to the session.
  Until then the sweep leaves the task alone.
- The record comment says when, the stage and gates, and per candidate the
  branch and tip (and pull request), the merge commit (from git, or from
  `gh pr view --json mergeCommit`), the method, the change kind, files and
  lines, and the check. The finish writes its own comment and status change
  with the same actor, so the activity lists both.

## 7. Production: push and deploy are out of scope

Decided with the owner: auto-merge stops at `main`. Pushing `main` needs the
owner's go-ahead (`AGENTS.md`) and `make deploy` only runs by hand on `main`.
A merged-but-not-pushed state is already shown from git (branch graph), so it
needs no new surface.

## 8. Record and revert

Every auto-merge writes:

- a task comment by the actor `fuda-auto-merge`: time, branch, merge commit,
  method, the pull request's author (`pr` only), which stage and which gates passed, changed files and lines, the check
  result (command, exit status) and the verification line used,
- an activity entry with the same actor, so queries by actor list them. The
  sampling view builds on this.

Revert is manual. For `local-merge`: `git revert -m 1 <merge commit>` on `main`,
using the merge commit from the comment. For `pr` with the merge method: the
GitHub revert button, or `git revert` of the merge or squash commit. fuda does
not get a revert button in the first implementation. When the owner finds a
problem in sampling, the revert goes in as an ordinary change, and the follow-up
task is the existing "register what went wrong" flow. A revert button can be
added if reverts turn out to be frequent.

A project can switch auto-merge off at any time. Pending evaluations stop at
the next gate 1 check, and already merged work is unaffected.

## 9. Not covered, and implementation tasks

Not covered: automatic push or deploy, auto-merge of branches that touch
instruction files, merging into a branch other than the repository's main
branch, and the sampling view.

Implementation tasks, in order (each its own fuda task):

1. Settings and classification: `auto_merge`, `auto_merge_check_command`, the
   shared documentation and test classifier, size measurement, API and web
   settings.
2. Gate evaluation and the candidate reason text, wired into the finish
   candidates without merging yet (dry run, visible to the owner).
3. fuda-run checks: the throwaway merge worktree, the stored result, timeouts,
   the shared load guard.
4. The merge trigger on session end plus the sweep, both integrations, the
   `needs_you` outcome and the record (section 8). Stage 1 is complete here.
5. Stage 2: read the verification line, add the `code` value. Blocked on the
   verification skill.
