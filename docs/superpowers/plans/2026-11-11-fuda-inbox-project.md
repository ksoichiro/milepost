# Inbox project (inbox slice 2)

Implements section 3 of
[the inbox design](../specs/2026-11-11-fuda-inbox-design.md): one project
flagged as the inbox, shown first in the rail, reachable from the command
palette from any page, with a "Sorted recently" list of the tasks moved out
of it. Sorting itself is slice 3.

## Tasks

- [x] **1. Migration and store rules.** Migration `00045_project_inbox.sql`
  adds `projects.inbox INTEGER NOT NULL DEFAULT 0` and a unique index on
  `inbox WHERE inbox = 1`. `model.Project.Inbox`, `UpdateProjectInput.Inbox`.
  `UpdateProject` with `inbox: true` clears the flag on the old inbox first,
  then sets it, in the same transaction. Refused with 422: the flag on a
  project with `repo_path` (or a `repo_path` on the inbox, in the same or a
  later request), archiving the inbox, the flag on an archived project.
  `SetProjectRepository` refuses the inbox (422). Tests for each rule and
  for moving the flag between projects.
- [x] **2. Projects list order.** `ListProjects` and
  `ListProjectSummaries` put the inbox first, then by prefix, so every
  client (rail, phone menu, CLI, MCP) shows it first. Test.
- [x] **3. Export and restore.** `inbox` is part of the project snapshot.
  Import rejects a snapshot with two inbox projects or an inbox with
  `repo_path`. Round-trip test.
- [x] **4. Moved-out list.** `Store.ListMovedOut(prefix, since)` returns the
  tasks whose alias in the project was created after `since` and that are
  not in the project now, newest move first, one row per task (its latest
  alias): old display ID, moved-at time, and the task as it is now. `GET
  /api/v1/projects/{prefix}/moved-out?days=7` (1 to 30, default 7),
  `Client.ListMovedOut`. Tests in store and server.
- [x] **5. CLI and MCP.** `fuda project show` prints `inbox: yes|no`, and
  `fuda project update --inbox[=false]` sets it.
  `list_projects` marks the inbox (`[inbox]`) in its text. The MCP server
  instructions say tasks with no clear project go to the inbox, within
  1500 bytes. Regenerate `web/openapi.json` and the web schema. Tests.
- [x] **6. Settings.** "Use as inbox" checkbox in the project settings.
  While it is on, the repository path field and Create repository are
  replaced by a note, and "Archive project" is disabled with the reason.
  Component tests.
- [x] **7. Rail and phone menu.** The inbox is listed first (the server
  order) with a `lucide-react` `Inbox` icon in place of the prefix chip and
  its open count. Component tests.
- [x] **8. Palette "Add to inbox".** Offered only when an inbox exists. It
  opens the quick-add sheet (`NewTaskSheet`) over the current page and
  creates the task in the inbox's default status. Component tests.
- [x] **9. "Sorted recently".** Below the open tasks of the inbox list, the
  moved-out list of the last 7 days (old ID, new ID linked, target project,
  title), each with "Move back", which calls the move operation with the
  inbox as target and shows a refusal's message inline. Component tests and
  an e2e flow (flag a project, add from the palette, move out, move back).
