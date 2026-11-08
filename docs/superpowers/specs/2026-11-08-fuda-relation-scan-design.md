# Duplicate and related task scan

Design for asking an AI which tasks of a project duplicate or relate to a given
task. It is separate from refine (`2026-10-25-fuda-refine-design.md`, section 2
Non-goals): refine runs on every task and must stay quick, this runs only when
the owner asks. Where they differ, this document wins.

## 1. Decisions

Settled by the owner on the task:

- Started by a button on the task detail ("Find duplicates" in the Related
  section). Not part of refine, not periodic.
- The result is a card per candidate with a one-click Link, not only a comment.
- A duplicate may be stored with a kind other than `related`. fuda already has
  the directed `duplicates` kind, so it is used.
- Every task of the project is compared. Finished and canceled tasks are
  included, other projects are not.
- The model sees title, body and comments of each task.

## 2. Design

- **Storage** (migration `00036`): `relation_scans` (one row per run: task,
  state `running` / `succeeded` / `failed`, actor, backend, how many tasks were
  compared, error) and `relation_candidates` (scan, other task, kind, reason,
  status `pending` / `linked` / `dismissed`). One running scan per task. At
  server start a running scan becomes `failed`.
- **Kinds** are seen from the scanned task, like a link request: `related`,
  `duplicates` (the scanned task repeats the other) and `duplicated_by`.
- **Input**: the other tasks of the project that are not linked to the task
  yet. Comments written by fuda itself (refine proposals, auto-start notes) are
  left out. Detail per task is shrunk in three steps until the text fits
  200 KiB: 800 bytes of body and the newest 3 comments of 300 bytes, then 300
  bytes of body, then the title only. If even titles do not fit, the least
  recently updated tasks are dropped. FTS is not used: the whole project is
  compared by default, and shrinking keeps every task visible.
- **Call**: one `claude -p` (or `codex exec`) run with no tools and no MCP, in
  an empty temporary directory, 5 minutes, the refine model of the backend,
  structured output `{candidates:[{id, kind, reason}]}`. At most 10 candidates.
  The task text is data inside `<scan_data>`, marked as untrusted. With no
  other task to compare, no call is made.
- **Stored result**: candidates that name an unknown task, the scanned task
  itself, another project, an already linked task, or an unsupported kind are
  dropped, as are repeats.
- **Linking**: setting a candidate `linked` creates the relation in the same
  transaction with the rules of `LinkTasks`. A refused link (for example a
  duplicates cycle) leaves the candidate pending and answers 422. `linked` is
  final: unlink the tasks to undo it. `dismissed` can go back to `pending`.

## 3. API

- `GET /api/v1/tasks/{id}/relation-scans`: the newest scan with its
  candidates, as a list of zero or one.
- `POST /api/v1/tasks/{id}/relation-scans`: starts a scan, 201 with the running
  scan, 409 while one runs, 503 when refine is unavailable.
- `PATCH /api/v1/relation-candidates/{id}`: `{status}`.

## 4. Web

The Related section gets a "Find duplicates" button. The newest scan shows
below the buttons: a status line while running (polled), the failure, "nothing
found", or one card per pending candidate with its kind, the other task, the
reason, and Link and Dismiss.

## 5. Non-goals

- CLI and MCP commands. The HTTP API is enough for now.
- Automatic or periodic scans.
- Scanning across projects.
- Keeping the history of scans in the UI (only the newest is shown).
