# Close finished tasks that ask nothing of the owner

Status: accepted, 2026-12-29 (first draft 2026-11-28). Builds on
`2026-11-23-fuda-gated-auto-merge-design.md` (the finish job, the verification
line, `model.ClassifyChange`) and `2026-11-02-fuda-agent-merge-only-design.md`
(Merge without finishing).

The draft covered only tasks whose work an agent merged. The accepted version
adds tasks that produced nothing to merge (research, registering tasks), looks
at sessions that are idle and not only at stopped ones, and asks for a
completion record from the agent.

## 1. Goal

When an agent merges its own work (`gh pr merge` for `pr`, `git merge --no-ff`
for `local-merge`), or finishes work that has nothing to merge, the task stays
In Progress until the owner finishes it. Its session and worktree stay too. The
gated auto-merge does not help: it only looks at open candidates.

The goal is to move such a task to Done, end its session and remove its
worktree when nothing is left for the owner, and to leave it open, with the
reason on screen, when something is.

Closing is not merging. It changes no branch that holds work and nothing on
GitHub, so it needs no checks of its own.

## 2. How the owner uses it

When: once per project, and then only to see why a task stayed open.

1. Open the project's Settings and turn on **Close finished tasks
   automatically** (below the automatic merge settings). It is off by default.
   Nothing else has to be set, and it does not depend on Automatic merge.
2. Agents work as before. When one is finished and asks nothing, its task moves
   to Done, the session ends and the worktree is removed. A comment by
   `milepost-auto-close` on the task says so and lists what the decision rests
   on.
3. When a task stays open, open its Agent tab. A line above the conversation
   says "Not closed automatically:" and names every condition that is not met,
   for example "the agent recorded no completion" or "verification skipped".
   Do what it names, or press Finish as before. The line is information only.
   It raises no badge and no notification.
4. To get a closed task back, move it to In Progress and start or resume a
   session. The branch is gone when it was merged or empty, like after any
   other finish.

The setting has no effect on tasks that are waiting, done or canceled, or that
have unmerged work. Turning it off stops the closing at once.

## 3. Decisions

- **A project setting, on or off.** `auto_close_merged` sits next to
  `auto_merge` and is independent of it. Reusing `auto_merge` was rejected: "may
  milepost merge" and "may milepost close what is finished" are different
  questions.
- **Close at once.** No grace period. The owner can reopen the task.
- **Facts first, the agent's word second.** milepost works out what it can by
  itself. The agent's completion record is required on top, and can only make
  the result stricter. It never lets something through that the facts do not.
- **Unknown means keep.** What cannot be read or decided keeps the task open.
- **The strictest change decides.** With several merged changes, one that does
  not qualify keeps the whole task open.
- **No AI review of the final report.** It could be added later, and then only
  as one more reason to keep a task open.
- **The close is "Finish without merging"**, run by the actor
  `milepost-auto-close`, followed by one record comment. Session cleanup and
  worktree removal stay in one place.
- **Production deploys are not a condition** (section 7).

## 4. Conditions

All of them must hold.

| # | Condition | Kept when |
| --- | --- | --- |
| 1 | The project has the setting on | It is off or the project is archived |
| 2 | The task is open | It is done, canceled or waiting |
| 3 | Its sessions are at rest | One is not idle, stopped or ended, has an attention mark, waits for a planned resume, or has a message that was not delivered. No session at all also keeps the task |
| 4 | The work was not merged by the owner | The owner pressed Merge for one of the changes |
| 5 | Nothing is unmerged | An open pull request, a pull request closed without merging, a branch with commits that are not merged, or a worktree with changes |
| 6 | Nothing is open in the task | The description has an unanswered blank (`refine.FindBlanks`), one to ask during the work included, or the task has the label `needs-device-check` |
| 7 | Every merged change qualifies | See section 5 |
| 8 | The agent recorded completion | See section 6 |

An idle session is included because an agent that has finished its turn stays
idle for up to the idle timeout, and that is the usual state of finished work.
A session that the idle timeout stopped counts like any stopped one. Being idle
or stopped is not taken as a sign of completion: only the record is.

What is merged is read again for each evaluation:

| Integration | Merged means | Merged head |
| --- | --- | --- |
| `pr` | GitHub says `MERGED` for every pull request of the task's sessions. The watcher's stored state lags and is not used. | The pull request's head commit |
| `local-merge` | The recorded branch reads as merged | The tip that was merged |

A pull request recorded on the task that belongs to none of its sessions keeps
the task open unless it is merged, because milepost cannot tell what it is for.

**Nothing to merge.** Every session has a branch from its start, so a task that
produced nothing still has one. A branch whose tip is the commit the session
started from holds no work and is ignored. A task with only such branches and no
pull request has nothing to merge and passes conditions 5 and 7.

**Worktrees.** For every unfinished session whose worktree is still there,
the branch must point at the start commit or at a merged head, and the working
tree must have no changed or untracked files compared with it. This catches work
committed after the merge.

## 5. Merged changes

For each merged change the evaluation reads two things. The first match decides.

- The verification line of the merged head (`verdictFor`, the same as gate 8 of
  the automatic merge).
- The changed files, from the pull request or from
  `git diff --name-only <merge>^1 <merge>`.

| # | Condition | Result |
| --- | --- | --- |
| 1 | Verification is `fail` | Keep. The merged work is known to be broken. |
| 2 | Verification is `skip` | Keep. The agent asks the owner to look. |
| 3 | The files are unknown | Keep. |
| 4 | A file matches an instruction path | Keep. What agents are told changed, so the owner closes the task. |
| 5 | Verification is `pass` | Close. |
| 6 | Documentation or tests only | Close. No verification line is needed. |
| 7 | Anything else | Keep. |

`fail` and `skip` come before the change kind: an agent that wrote `skip` on a
documentation change meant it. A line for an earlier head does not match and
counts as no line.

On a Remote Runner the files of a `local-merge` change are read by a job on the
runner that holds the repository. When it is offline or too old to know the job,
the files are unknown.

## 6. The completion record

The agent writes one line in a comment on its task, as the last thing it does:

```
Completion: done
Completion: needs-owner <what the owner has to do or decide>
```

`done` means that the work the task asks for is complete and that nothing is
asked of the owner: no permission, no answer, no look, no manual step.

- Only a comment by the agent of one of the task's sessions counts, like the
  verification line.
- The newest record wins. `needs-owner` keeps the task open and its text is
  shown as the reason.
- A record does not count when the owner wrote to a session of the task after
  it, or when a session was started after it. The new request is not covered
  by what the agent said before.

`make deploy` and a push of `main` are not requests to the owner in this sense
(section 7).

## 7. Production deploy is not a condition

`make deploy` stays manual and milepost has no way to know it finished. A merged
but unpushed branch still shows in the Branches graph. An agent for whose work
the deploy matters writes `Completion: needs-owner`, and the task stays open.

## 8. When it runs

- **A session ends or becomes idle.**
- **The 5 minute sweep.** `local-merge` has no watcher, and a record can be
  written at any time.
- **The pull request watcher reads MERGED for the first time.** A `pr` merge
  does not wait for the next sweep.

All of them start the same evaluation of one task. It is skipped while the
automatic merge evaluates the task, and the lock of a finish keeps the two from
closing it at once. The automatic merge goes first, where it applies. The conditions are read again right before the close.
A start during another evaluation of the same task makes that one look again
when it is done, because it may have read the task before the change.

## 9. API and screen

- `projects.auto_close_merged` (boolean, default false), in `Project`, its create
  and update inputs, exports, `milepost project show` and
  `milepost project update --auto-close-merged`.
- `GET /api/v1/tasks/{id}/auto-close` returns `enabled`, `close`, `reasons` and
  `basis`. With the setting off, or for a task that is not open, it answers
  `enabled: false` without reading GitHub or git.
- Project Settings: the checkbox of section 2.
- Agent tab: the line of section 2. It is shown only when the evaluation says
  keep and at least one session exists. While a session is working it is hidden,
  since "a session is running" tells the owner nothing.

**The record comment**, by `milepost-auto-close`:

```
Closed automatically: the work is finished and nothing is left for the owner.
- <pull request or branch>: merged at <head>, <kind>, `<verification line>`
- Nothing to merge: no branch or pull request holds work
- Completion record: `Completion: done` by <agent>
```

A kept task gets no comment and no attention mark: it is the normal case, and
the sweep would repeat it.

## 10. Not covered

Closing a task whose work the owner merged by hand, closing on a push or deploy,
tasks without any agent session, and undoing a close.
