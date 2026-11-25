# fuda branch tracking: following changes without pull requests

Status: decided in conversation on 2026-11-06. Refines the pull requests
design (`2026-10-30-fuda-pull-requests-design.md`, whose non-goal "Recording
branches that never got a PR" this document lifts), the PR status design
(`2026-10-31-fuda-pr-status-design.md`) and section 4.10 of the agent sessions
design (`2026-10-31-fuda-agent-sessions-design.md`, "Merge and finish").
Those documents win where this one is silent.

## 1. Intent

Pull requests can be a cost problem when GitHub Actions runs on every one of
them (AGENTS.md, "Pull requests and checks while CI is off"), and may stay one
after fuda goes public. A pull request is also the
only structured link between a task and its change, because task IDs are never
written into the tracked repository. Without PRs, fuda loses that link.

This lets an agent record a branch (and its head commit) on a task, derives
from git alone whether that branch reached `main` and `origin/main`, and lets
a project choose `local-merge` so that "Merge and finish" runs
`git merge --no-ff` locally instead of `gh pr merge`.

## 2. Goals, non-goals, anti-goals

### Goals

- Record a branch name and head SHA on a task without a PR.
- Show a stage per recorded branch: `branch` (exists or recorded, not merged),
  `merged` (merged into local `main`), `pushed` (the merge is in `origin/main`).
- A project setting `integration` (`pr` default, `local-merge`) selects what
  "Merge and finish" and "Merge only" do.
- fuda sessions record their own branch automatically.

### Non-goals

- Squash or rebase merges. The ancestry check cannot see them, so such a
  branch stays at stage `branch`. This is a documented limit, not a bug.
- Deploy state (git cannot tell).
- A configurable target branch. It is `main` for now.
- Running `git fetch`. `origin/main` is whatever the local clone has.
- Replacing PR records or the PR status display. They stay as they are.

### Anti-goals

- Writing the task ID anywhere in git (messages, notes, branch names).
- A merge that touches a dirty or wrong-branch main checkout.
- Git calls without a timeout, or git errors failing a task read.

## 3. Decisions

### 3.1 Data (my call: a separate table)

The task proposed generalizing `pull_requests`. That table carries a lot of
watcher state, so a new table is used instead and PRs stay untouched:

`task_branches(id, task_id, branch, head_sha, agent_id, actor, created_at,
updated_at, UNIQUE(task_id, branch))`. `head_sha` may be empty (unknown).
Recording the same branch again fills in a non-empty `head_sha` and
`agent_id` (like `LinkPullRequest`) and writes no activity. A new record writes
activity `branch` and event `branch.added`. Removal writes `branch.removed`.
Branches are part of the JSON export (`TaskSnapshot`/import) so a restore keeps
them; older snapshots without the field still import.

### 3.2 API, CLI, MCP

- `POST /api/v1/tasks/{id}/branches` body `{branch, head_sha?, agent_id?}`,
  `DELETE /api/v1/tasks/{id}/branches/{branchId}`. `TaskDetail.branches`
  lists them oldest first, each with `merge` (3.3) computed on read.
- `main`, `master` and `HEAD` are rejected with 422 (they name no feature
  branch). A `head_sha` must be 7 to 40 hex characters.
- CLI `fuda branch add <ID> [--branch B] [--sha S]` and `fuda branch remove`.
  Branch and SHA default to the current directory's git branch and `HEAD`,
  like `localpr.go`. `FUDA_AGENT_ID` fills `agent_id`.
- MCP tool `record_branch` (id, optional branch, optional head_sha) with the
  same local filling in the stdio server. The `finishNote` and the plugin
  skill say: with no PR, call `record_branch` instead of `link_pull_request`.
- A fuda session records its branch when it starts (head SHA empty), and
  again with the branch tip just before its worktree is removed at finish, so
  the SHA survives branch deletion.

### 3.3 Merge state from git

For a record with project `repo_path` set, run git there with a 5 second
timeout per command (`git -C repo_path ...`, no shell):

1. Tip: `git rev-parse --verify -q refs/heads/<branch>` if it exists, else
   `head_sha`. No tip: stage `branch`, `known=false`.
2. Find the merge commit: `git rev-list --merges --ancestry-path --reverse
   <tip>..main` (cap 500). The first commit `M` whose second parent contains
   the tip (`merge-base --is-ancestor tip M^2`) and whose first parent does not
   (`! ... tip M^1`) is the merge of this branch. None found: stage `branch`.
   This makes a fresh branch whose tip is an ancestor of `main` count as
   unmerged, and ignores fast-forward and squash merges (non-goal).
3. Pushed: `merge-base --is-ancestor M origin/main`. A missing `origin/main`
   gives stage `merged`.

Result `BranchMerge{Stage: branch|merged|pushed, MergeCommit, Tip}`. Any git
error or missing `repo_path` yields `Stage: branch` plus `Error` text, never a
failed request. The check runs when a task detail is read (not on lists, not in
the watcher). `pushed` is final so it is stored in a `merge_commit` column and
skipped afterwards. Evaluation lives in a new `internal/gitstate` package
behind an interface so tests can fake it.

### 3.4 Web UI

The task detail gets a "Branches" section under Pull requests: branch name,
short SHA, stage as a badge (Branch / Merged / Pushed), merge commit short SHA
when known, remove button with the existing confirmation. The task list is not
changed (my call: the git check is not run on lists).

### 3.5 Integration setting and local merge

`projects.integration` (`pr` | `local-merge`, default `pr`) is editable in the
project settings next to the other agent settings, validated with 422.

With `local-merge`:

- `finish-candidates` lists the recorded branches that belong to the task's
  sessions (same `belongsTo` rule, by branch) and are at stage `branch`, as
  `PRStatus` with `URL = "branch:<name>"`, `Number = 0`, `Title = <name>`,
  `State = "OPEN"`, and `Mergeable` true unless `Reason` is set (3.5.1).
  The web dialog shows them as branches (no `#number`, no GitHub link).
- Merging a candidate runs, in `repo_path`: refuse unless the checked-out
  branch is `main` and `git status --porcelain` is empty, then
  `git merge --no-ff --no-edit <branch>`. On failure `git merge --abort` and
  report. fuda never pushes. GPG signing uses the server's git config.
- Everything else in Finish (status, stopping hosts, worktree removal with
  "merged" detection) keeps working: `prMerged` also treats a branch whose
  stage is now `merged` as merged.
- A project in `local-merge` mode ignores PR candidates for finishing.

3.5.1 The main branch is not fixed to `main`. It is the branch `origin/HEAD`
points at, else the only one of `main` and `master` that exists locally. When
both exist and `origin/HEAD` is unset it cannot be told, and the merge is
refused with that reason. Every `main` in this design (merge detection, Base,
the checkout check, the diff for instruction files, worktree removal) means
this branch.

3.5.2 Reasons a branch is not mergeable: "Main checkout is not on <main
branch>" (for example "Main checkout is not on master"),
"Main checkout has uncommitted changes", "Branch not found".

## 4. Documentation

AGENTS.md describes this: with `integration: local-merge`
fuda's Merge and finish is usable and `record_branch` replaces
`link_pull_request`. The PR design's non-goal points here.

## 5. Left to the builder

- Merge commits are created by the git of the server process. A
  `commit.gpgsign` setting or a hook that needs a TTY or a passphrase prompt
  can make the merge hang until the 2 minute timeout. The error then says the
  server's git may be waiting for a GPG passphrase or a terminal.
- Migration numbers, file and type names, exact CSS.
- Test strategy: real temporary git repositories for `gitstate`, fakes above it.
- Whether the web dialog shares components with the PR candidate list.
