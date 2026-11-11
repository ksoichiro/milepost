# fuda project branches: seeing the branch structure without a git client

Status: decided in conversation on 2026-11-08. Builds on the branch tracking
design (`2026-11-06-fuda-branch-tracking-design.md`) and the task dependencies
design (`2026-11-07-fuda-task-dependencies-design.md`, whose "Not done" item
"showing the base" this covers for the Branches section). Those documents win
where this one is silent.

## 1. Intent

The owner opens GitX to see which branch was cut from where, which ones are
merged and which task each belongs to. fuda knows the task side (recorded
branches, agent sessions) and already judges merge state from git, but only
one task at a time. This adds a project-wide overview and links it with the
task detail.

## 2. Decisions

- A table-like list of branches (not a commit graph). A graph can be a later
  task if the list is not enough.
- Branches that no task recorded are listed too, with "No task".
- A separate page `/p/<prefix>/branches` (Rail "Branches", palette "Show
  branch status"). The task list and task detail reads are not slowed down by
  it, except for the base lookup described in 2.3.
- Same data for `pr` and `local-merge` projects.

### 2.1 Data and API

`GET /api/v1/projects/{prefix}/branches` returns `ProjectBranches`:
`repo_path`, `branches`, `next_cursor`, `error`. Each `ProjectBranch` has the
name, `exists`, tip SHA, tip subject and time, `base`, `merge` (the existing
`BranchMerge`), `worktree` and `tasks` (display ID, title, record ID).

The rows are the local branches except `main` (newest tip first, ties by
name), then recorded branches whose git branch is gone (`exists=false`, judged
from the recorded SHA), which is how a merged and deleted branch stays visible.
The second group is skipped when listing failed.

The list is paged because every branch costs several git commands. The query
takes `limit` (default 20, at most 100) and `cursor`. `next_cursor` is the
opaque position behind the last row and is empty on the last page. The cursor
names the last branch (tip time and name, or the recorded name in the second
group), so branches created or deleted between pages do not shift rows. Only
the rows of the page are judged, but the tips of all branches are read for the
base lookup. The 30 second limit applies to one page. The web screen loads the
next page when the end of the list nears the viewport, and keeps loading until
the branch named by `?branch=` appears. `fuda branch list` and the Go client
follow the cursors and print every branch.
Git is run like branch tracking does (5 second limit per command, no shell, no
fetch). Any git problem becomes `error` text with a 200 response.

### 2.2 Base (where a branch was cut from)

`BranchBase{branch, commit, task_ids}`. For a branch `X` with fork point
`F = merge-base(X, main)`: the base is the nearest other local branch `Y` whose
tip is an ancestor of `X`, is not `X`'s own tip, and holds work of its own:

- `Y` not reachable from `main`: always a candidate.
- `Y` reachable from `main` (merged): a candidate only when its tip is `F` and
  it has a merge commit, so a branch cut from `main` after `Y` was merged does
  not point at `Y`, while one cut from `Y` before the merge still does.
- `Y` sitting at a plain commit of `main` without own work is never a base.

Several candidates: the one that descends from the others. No candidate: `main`
at `F`. `task_ids` are the other tasks of the project that recorded `Y`.
Squash, rebase and fast-forward merges stay invisible, as in branch tracking,
and the screen says so.

### 2.3 Task detail

`TaskBranch.base` is filled on read (best effort, absent when git cannot tell).
The Branches section shows "from `<base>` (ID)" when the base is not `main`,
links the branch name to the overview with that row highlighted
(`?branch=<name>`), and each overview row links its tasks to the task detail.
The extra git calls are three to four per recorded branch, each limited to
5 seconds.

### 2.4 CLI

`fuda branch list <PREFIX>` prints the same rows as text (`--json` prints the
response). `fuda task show` prints a `base:` line per branch. MCP is unchanged.

## 3. Not done

- Commit graph drawing (later done in `2026-11-11-fuda-branch-graph-design.md`).
- Showing the base on the Agent tab.
- Any write operation on branches (delete, rebase, merge).
