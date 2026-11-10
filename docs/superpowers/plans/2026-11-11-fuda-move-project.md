# Move tasks between projects (inbox slice 1)

Implements section 4 of
[the inbox design](../specs/2026-11-11-fuda-inbox-design.md): moving a task
to another project under a new ID, with the old ID kept as an alias.

## Tasks

- [x] **1. Migration and resolver.** Migration `00044_task_aliases.sql`
  creates `task_aliases(project_id, number, task_id)` with primary key
  `(project_id, number)`, `project_id` and `task_id` cascading on delete.
  `taskByDisplayID` looks up a live task first, then an alias, so every
  store caller resolves old IDs. Tests: an alias resolves in `GetTask`,
  comments, relations; a missing alias is still 404.
- [x] **2. Callers that compare prefixes.** `linkNewTask` (`related_to`)
  and `resolveParent` resolve first and compare the resolved task's
  project, not the prefix text. The filter language matches aliases for
  bare IDs and `parent:`. Outside the store, the refine and relation-scan
  managers and the agent close and finish checks read the project from the
  resolved task instead of the requested prefix. Tests for `related_to`,
  `parent`, the search ID stage and `parent:` with an old ID.
- [x] **3. `MoveTaskToProject`.** One transaction: refuse (same, archived
  or unknown target, parent or children, `blocks`, agent session, branch,
  pull request: 422; running Refine: 409), then map type, status
  (same name within the category, else the first status of the category
  by rank, else the default, so the category never changes needlessly),
  milestone (cleared), labels (same name), rank (last), number
  (`next_task_number`), `completed_at` (follows the category), insert the
  alias, record activity (`project` plus one row per changed field) and a
  `task.moved` event. Returns `MoveTaskToProjectResult{task, changes}`.
  Tests for each mapping rule and each refusal.
- [x] **4. Export and restore.** `ProjectSnapshot.task_aliases`
  (`number`, `task_id`), exported per old project. Import validates that
  each alias number is below `next_task_number`, unique in the project,
  not a live task number, and points at a known task. Round-trip test.
- [x] **5. API, client, CLI, MCP.** `POST /api/v1/tasks/{id}/project`
  `{"project": "PREFIX"}`, `Client.MoveTaskToProject`, `fuda task
  move-project ID PREFIX`, MCP `move_task_to_project`. Regenerate
  `web/openapi.json` and the web schema. Server, CLI and MCP tests.
- [x] **6. Web.** "Move" in the task detail header opens a dialog that
  lists the other unarchived projects. After a move the detail navigates
  to the new ID and says which fields the move changed. Opening an old ID
  replaces it in the address bar with the current one. Component tests and
  an e2e flow.
