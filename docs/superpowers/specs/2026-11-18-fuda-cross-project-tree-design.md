# fuda: parent, child and blocks links across projects, and the task map

Status: decided by the owner's answers on the task (2026-11-18). Changes
section 4.4 of `2026-10-24-fuda-design.md`, section 2 of
`2026-11-07-fuda-task-dependencies-design.md` and section 4.4 of
`2026-11-11-fuda-inbox-design.md`, which are updated to match.

## 1. Goal

Large pieces of work are studied before any code is written: understanding
the problem, splitting it, asking people, deciding. The work often spans
several repositories, so several fuda projects. An *undertaking* is one parent
task, usually in a project without a repository, whose children are the
study items and the implementation tasks handed to the projects of the
repositories involved. The parent task's detail shows the whole tree (the
map), so the owner can come back after days and see where everything stands
without rereading conversations.

This document covers the first step: links across projects and the map.
Item states for "waiting for an answer" and "decided", and a long-lived
session bound to an undertaking, come later and are shaped by using the map.

## 2. Decisions

### 2.1 Parent and child

- `parent_id` may name a task of any project. Cycles are still rejected.
- Creating a task with `parent` or setting it with an update accepts a task of
  another project. The old error `parent ... belongs to another project` is
  gone.
- The project task list stays flat and shows the parent's ID on a row, as
  before. A parent in another project shows its full ID like any other.
- The parent picker in the task detail searches all projects.

### 2.2 `related_to` on create

`related_to` of create task accepts tasks of any project, like `LinkTasks`
already does for `related`. The fallback that links the caller's agent
session task when `related_to` is empty keeps its same-project condition: it
guesses from the environment, and a guess should not cross projects.

### 2.3 `blocks` across projects

A `blocks` link may join tasks of different projects (option A of the task).
There is still one dependency kind. What a prerequisite means depends on
whether it is in the dependent task's project:

- **Same project:** unchanged (task dependencies design 2.2 to 2.6). The
  dependent task may start from the prerequisite's branch, and in
  `local-merge` mode it cannot be merged before the prerequisite's branch.
- **Another project:** the prerequisite only gates the start. While it is
  open (not `done` or `canceled`), auto start leaves the dependent task out of
  its candidates, whatever branches it has. Its branches are never offered as
  a base (they live in another repository), and it does not hold back a local
  merge. A manual start is not refused: the owner decides.

Cycles are rejected across projects as before.

### 2.4 Moving a task to another project

A task with a parent, children or `blocks` links can now be moved. The links
are kept: they no longer require one project. A link that was same-project may
become cross-project and then follows 2.3. Agent sessions, recorded branches
and pull requests still refuse the move, for the reasons in the inbox design.

### 2.5 The map

- The Children section of the task detail becomes the map: it lists every
  descendant, not only the direct children, indented by depth and in rank
  order inside each parent. Each row shows the status dot, the full display
  ID (so the project is visible), the title and the status name. A row opens
  that task, in its own project.
- The section heading shows the counts of descendants by status category
  (open ones first), so progress is visible without reading the rows.
- "Add child" creates the child in the parent's project, as before. A child in
  another project is created there with `parent` set, or attached with the
  parent picker.
- The tree comes from a new endpoint, `GET /api/v1/tasks/{id}/descendants`:
  every descendant as a task row (with `parent_id`, `prefix`, status and rank),
  ordered depth first. The client builds the tree from `parent_id`.

### 2.6 Export

- The JSON snapshot keeps `parent_id` as is. Restore checks that the parent is
  a task of the snapshot, in any project.
- The Markdown export lists children across projects under the parent.

## 3. Not covered

- States for items that wait for an answer or are decided, with who was asked
  and why (step 2 of the task).
- A session bound to an undertaking that reads and writes the map (step 3).
- A list of undertakings, or a rail entry for them (option B of the task,
  not chosen).
- CLI and MCP access to the descendants endpoint. `get_task` still returns
  the direct children.
- Moving a parent together with its children.
