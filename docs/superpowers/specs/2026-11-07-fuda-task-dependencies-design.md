# fuda task dependencies: starting a task from its prerequisite's branch

Status: decisions made by the owner on the task on 2026-11-07. Builds on the
auto start design (`2026-11-01-fuda-agent-auto-start-design.md`), the agent
sessions design (`2026-10-31-fuda-agent-sessions-design.md`) and the branch
tracking design (`2026-11-06-fuda-branch-tracking-design.md`), which win where
this document is silent.

## 1. Intent

With tasks A, B and C that must be built in this order, auto start used to
start all of them at once from `origin/HEAD`. B and C then stopped because
their prerequisite was not finished, and the owner had to merge A by hand
before B could go on. Now the owner links the tasks with a directed `blocks`
relation. Auto start leaves a dependent task alone until its prerequisite has
a branch, and then starts it on a branch cut from that prerequisite's branch,
so the whole chain can be built inside one auto start period.

## 2. Behavior

### 2.1 The `blocks` relation

`relations.kind` gets a second value, `blocks`. For it `task_a_id` is the
prerequisite and `task_b_id` the dependent task, so the `task_a_id < task_b_id`
check applies to `related` only (migration rebuilds the table). Rules:

- The tasks must differ. They may be in different projects
  (`2026-11-18-fuda-cross-project-tree-design.md` 2.3). Branches only make
  sense in one repository, so sections 2.2 to 2.6 apply to prerequisites in
  the dependent task's project. A prerequisite in another project only keeps
  auto start waiting while it is open.
- A link that would close a cycle (A blocks B, B blocks C, C blocks A) is
  rejected with 422.
- The API takes the kind from the point of view of `{id}`: `blocks` (`{id}`
  blocks `other`), `blocked_by` (`other` blocks `{id}`) or `related`.
  `blocked_by` is only an input alias. The same three words are the `kind` of
  the entries in `TaskDetail.related`, again from the point of view of that
  task. Unlinking takes the same kinds.
- CLI: `fuda link add|remove A B [--kind related|blocks|blocked_by]`. MCP
  `link_tasks` and `unlink_tasks` accept the same `kind`.
- A prerequisite is *open* while its status category is not `done` or
  `canceled`.

### 2.2 When a dependent task may start

For the tasks that auto start considers (todo, no live session, not tried in
this period):

- No open prerequisite: unchanged, the task starts from `origin/HEAD`. A
  project can also let the finish of the last prerequisite start it outside the
  windows (`2026-12-24-milepost-auto-start-unblocked-design.md`).
- Otherwise the task is left out of the candidates for now when
  - any open prerequisite has no recorded branch with a head SHA (the SHA is
    set when the agent calls `record_branch` after committing, when the
    session finishes, and, in pull request mode, whenever the pull request
    watcher reads the pull request head: the watcher checks right after
    `link_pull_request` and follows later pushes. The watcher updates only an
    existing branch record whose name equals the pull request's branch, writes
    no activity, and clears the stored merge commit when the SHA changes. A
    pull request without a matching branch record, such as one opened outside
    a fuda session, changes nothing), or
  - more than one open prerequisite is left (one branch can only be derived
    from one base, so the task waits until at most one is open).
- Otherwise the task is a candidate and its base is the branch of the single
  open prerequisite (when several branches are recorded, the newest one with a
  head SHA).

Being left out is not a failure and the task is not marked tried, so every
tick of the period checks it again. A prerequisite that becomes done or
canceled stops constraining its dependents (its changes are expected on
`main`).

### 2.3 Where the branch is cut

`Worktrees.CreateFrom` starts the new branch at the tip of the base branch:
`refs/heads/<branch>` when it exists in the repository, else the recorded head
SHA when that commit exists, else the start fails. Without a base it behaves
as before (`origin/HEAD`, else `HEAD`). Git needs no fetch for this: agent
worktrees live in the project's own repository.

Once the prerequisite's branch is merged into `main` while the dependent task
keeps working, nothing is done: the work goes on on the derived branch.

### 2.4 Manual start

`POST /api/v1/tasks/{id}/agent/sessions` takes an optional `base_branch`.
Empty means `origin/HEAD` as before. A value must be a recorded branch of one
of the task's `blocks` prerequisites (any status), else 422. The Start agent
dialog shows a "Branch from" select only when the task has such branches. It
defaults to the newest branch of an open prerequisite, with `Default branch`
as the other choice.

### 2.5 Showing it

The start comment names the base: ``Started agent session `...`, worktree
`...`, branch `...`, branched from `<base>` (PREREQ-ID).``. The task detail
lists the relations with their direction.

### 2.6 Merge and finish

In `local-merge` mode a branch of the task is not mergeable while a
prerequisite (`blocks`) that is not done or canceled still has a recorded
branch at stage `branch`. The reason is `Merge <ID> first`. Merging in
dependency order then keeps `main` history in order, and the dependent
branch's merge brings nothing unexpected. Pull request mode is unchanged: a
pull request derived from another branch is merged on GitHub as the owner
decides.

## 3. Not done

- Several unmerged prerequisites on one task (it waits, see 2.2).
- Retargeting or rebasing a derived branch after its prerequisite was merged.
- Showing the base on the Agent tab (only the start comment shows it).
