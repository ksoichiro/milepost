# fuda polish: design for roadmap slice 3

Date: 2026-10-25. Status: draft for review.

Refines section 5 (slice 3) of [the fuda design](2026-10-24-fuda-design.md)
and the task list, milestones, and settings screens of
[the web UI design](2026-10-24-fuda-web-design.md). Everything in those two
documents still applies unless this one says otherwise.

## 1. Intent

Slice 3 was listed as "drag and drop, Markdown export, backup command,
launchd templates, webhook delivery". Two of those already shipped in
slice 1 (`fuda data backup` with `VACUUM INTO`, and the two launchd
plists under `deploy/launchd/`). Webhook delivery is deferred to slice 4
(reasoning in section 2). What remains is two independent pieces:

1. **Drag and drop** in the web UI, so the morning triage can reorder
   and reprioritize with the mouse instead of only `Alt+↑/↓` and
   buttons. Keyboard and buttons stay; drag is an addition.
2. **Markdown export** (`fuda data export --format markdown`), so the
   whole tracker can be grepped, pasted into an agent prompt, or
   published as plain files.

Both are small. They share a slice because neither justifies its own
design conversation, and together they close section 5 item 3.

## 2. Goals, non-goals, anti-goals

### Goals

- Every list that today reorders with up/down buttons also reorders by
  dragging a row: tasks (in all three groupings), milestones, statuses,
  task types.
- Dragging a task into another group changes the grouping field
  (priority, status, or milestone) and places the task at the drop
  position in one operation. The owner confirmed this is the expected
  behavior.
- `fuda data export --format markdown --out DIR` writes one Markdown
  file per task with YAML front matter, as described in section 4.11 of
  the main design, and does so through the existing HTTP export.
- Bundle budget (`make web-size`, 256000 gzipped bytes) and `make ci`
  stay green.

### Non-goals

- Webhook delivery. The owner's candidate consumers are Discord or Slack
  notifications and a handoff to Paseo. Discord and Slack each expect
  their own JSON shape, so a raw event POST would not reach them without
  a formatter, and the Paseo handoff is an explicit action against
  Paseo's API rather than an event broadcast. Both are designed together
  with "agent launching" in slice 4. The `events` table keeps being
  written as today.
- Drag and drop on touch devices. Later added by
  [the touch reorder design](2026-10-27-fuda-touch-reorder-design.md).
- Dragging tasks between projects, dragging to change `parent`, and
  multi-select drag.
- Markdown import. Markdown is an output only; JSON remains the
  round-trip format.
- Rendering Markdown export on the server or offering it as a download
  in the UI.

### Anti-goals

- A drag that can leave the UI and the server disagreeing. Every drop
  ends in one request whose success or failure decides the final state.
- Making click-to-select feel sticky because a row is also a drag
  handle. Selecting, opening, and inline edits must work exactly as
  before.
- Breaking `fuda data export --format json` or changing the snapshot.

## 3. Constraints

- The CLI never opens the database (main design 4.2). Markdown export
  therefore renders on the client from the JSON snapshot the server
  already returns from `GET /api/v1/data/export`.
- The rank model is one project-wide `rank` per task (main design 4.4).
  A drop position inside a group is expressed as "before or after the
  neighbor row" with the neighbor's display ID, exactly like the
  existing move endpoint.
- Web stack and pins from the slice 2 plan header; new dependencies are
  pinned to exact versions.
- Comments and identifiers in English; conventional commits; files end
  with a newline.

## 4. Decisions

### 4.1 Where dragging is available

Superseded by [the touch reorder design](2026-10-27-fuda-touch-reorder-design.md), section 4.1.

Dragging is enabled when the primary pointer is fine
(`matchMedia("(pointer: fine)")`), independent of viewport width. A
MacBook at a narrow window still drags; a phone or tablet does not, and
keeps the buttons from slice 2. The decision is evaluated once per
session; a hybrid device that changes pointer kind mid-session is not a
case the owner has.

### 4.2 Library and interaction

Use `@dnd-kit/core` (exact version chosen at planning time and recorded
in the plan header). `@dnd-kit/sortable` is not needed: the lists are
one flat set of rows and headers per screen, and the drop side is
decided from the pointer position, not from a sortable index. Native
HTML5 drag events were rejected: their drag image and drop feedback are
poor and inconsistent across browsers, and dnd-kit is small enough to
fit the budget. The builder confirms the gzipped size with
`make web-size` in the first task and stops if the budget would be
exceeded.

Interaction, the same on every list:

- The whole row is the drag source for tasks, so the user does not have
  to aim at a handle. A pointer sensor with an activation distance of
  about 6 px keeps clicks, double clicks, and chip popovers working as
  before. Milestones, statuses, and task types already draw a grip icon;
  that icon becomes the drag handle and the rest of the row keeps its
  inline editing.
- While dragging, the source row stays in place at reduced opacity and
  a lightweight overlay follows the pointer (dnd-kit `DragOverlay`). A
  2 px insertion line marks where the row will land. Rows do not
  animate apart; the list is dense and the insertion line is enough.
- Dropping outside any list cancels. Escape cancels.
- The dragged task becomes the selected task when the drag starts, so
  the keyboard and detail pane follow it. It stays selected when the
  drag is cancelled or the drop fails.
- dnd-kit's keyboard sensor is not enabled; the keyboard moves from
  slice 2 (`Alt+↑/↓`, `Alt+Shift+↑/↓`) remain the keyboard path and the
  accessible alternative.
- Each drop sends exactly one request (4.3) with an optimistic update.
  On error the list reverts to the server state and the existing toast
  shows the problem detail.

Group headers are drop targets too, so a task can be dropped into an
empty group (statuses with no tasks are shown empty on purpose, see the
web design 4.3).

### 4.3 What a drop sends

Three cases, decided by the drop position:

1. **Same group, between rows.** `POST /api/v1/tasks/{id}/move` with
   `before` or `after` set to the neighbor's display ID. Unchanged from
   slice 2.
2. **Different group, between rows.** `PATCH /api/v1/tasks/{id}` with
   the grouping field and the position in one body (4.4). The server
   applies both in one transaction, so the list never shows a task that
   changed group but not position, or the reverse.
3. **Different group, dropped on the header.** `PATCH` with only the
   grouping field. In priority mode the server places a task whose
   priority changed at the end of the new group (4.4), which is the same
   place any other priority change gets. In status and milestone modes
   the task goes before the first row of its own kind (open or finished)
   in the target group, and an empty target group leaves the rank
   unchanged.

The grouping field per mode:

| Mode | Field | "No ..." group |
|------|-------|----------------|
| `priority` | `priority` | `clear_priority: true` |
| `status` | `status` (status name) | not applicable |
| `milestone` | `milestone` (milestone name) | `clear_milestone: true` |

Finished tasks are sorted after open tasks inside a group (web design
4.3), which is a display order, not rank. To keep the insertion line
honest, drop positions are only offered between rows that share the
dragged task's open/finished state (plus group headers). An open task
can therefore never be dropped "after" a finished row and then jump
back above it. The one remaining jump is intended: dropping an open task
into a `done` or `canceled` status group finishes it, and the row then
sits among finished rows, which is what the user asked for.

A drop runs the normal `UpdateTask` rules with no extra validation and
no bypass: `completed_at` is set or cleared by the status category, and
any 409 or 422 the server would return for the same `PATCH` typed by
hand (for example a compare-and-set conflict) reverts the drop and shows
the toast. The component tests cover one rejected drop.

Milestones, statuses, and task types have one group each, so they only
ever use their existing move endpoint.

### 4.4 Server change: position in `PATCH /api/v1/tasks/{id}`

`UpdateTaskInput` gains the three optional fields of `MoveInput`:
`after`, `before`, `position`. Validation is the same as for the move
endpoint (at most one of the three; `before`/`after` take a display ID
in the same project and not the task itself; `position` is `top` or
`bottom`). When any of them is present, `UpdateTask` recomputes `rank`
inside the same transaction as the field updates, after the field
updates, and appends the same `task.moved` event the move endpoint
appends, in addition to the `task.updated` event and activity entries
it already writes. The compare-and-set `expected_updated_at` applies to
the whole request.

When none of the three is present and the priority changes (including
`clear_priority`), `UpdateTask` instead moves the task after the last task
that already has the new priority, in the same transaction, and appends
`task.moved`. A priority group with no other task leaves the rank
unchanged. This applies to every caller, so the web UI, the CLI and MCP
tools agree, and filters that hide rows in the list do not matter. The
web client's optimistic update mirrors the rule.

A `PATCH` whose body carries only a position and no field is valid and
behaves exactly like the move endpoint (rank rewritten, `updated_at`
bumped, `task.moved` appended, even when the task already sits there).
There is no "at least one field" rule.

This mirrors `CreateTaskInput`, which already accepts `position`. The
move endpoint stays as the dedicated way to reorder without touching
fields; the CLI and MCP tools are not extended (the UI is the only
consumer, as with the status and type move endpoints in slice 2). The
OpenAPI document and `web/src/api` types are regenerated.

### 4.5 Markdown export

`fuda data export --format markdown --out DIR` fetches the JSON snapshot
([in pieces](2027-01-01-milepost-streaming-snapshot-design.md)) and writes:

```
DIR/
  MOD/
    README.md
    MOD-1.md
    MOD-2.md
  WEB/
    ...
```

One directory per project, named by prefix. `--out -` is rejected for
Markdown. `DIR` and the project directories are created when missing.
Existing files with the same names are overwritten; other files in the
directory are left alone (the owner may keep the tree in a Git
repository and wants deletions to be visible as deletions there, not
silently done by the tool). `--project PREFIX` (repeatable) limits the
export to the named projects; without it all projects, including
archived ones, are written.

Each task file:

```markdown
---
id: "MOD-42"
project: "MOD"
title: "Add a boss arena"
type: "feature"
status: "In progress"
status_category: "in_progress"
priority: "P1"
milestone: "v0.3"
parent: "MOD-40"
children: ["MOD-43", "MOD-44"]
related: ["WEB-7"]
created_at: "2026-10-24T09:12:33Z"
updated_at: "2026-10-25T01:02:03Z"
completed_at: null
---

# Add a boss arena

<body as stored>

## Comments

### claude-code, 2026-10-25T01:02:03Z

<comment body>
```

Rules:

- Every string in the front matter is double quoted and escaped so the
  result is valid YAML whatever the title contains. Nullable fields are
  written as `null` rather than omitted, so the set of keys is stable
  for grep. `children` and `related` are always present, possibly `[]`.
- Timestamps are RFC 3339 in UTC, as the API returns them.
- The body is written verbatim; a null or empty body leaves nothing
  between the title and the next section. Comments use `created_at`
  only; edits are not marked. The "Comments" section is omitted when
  there are none. Activity is not exported; it is in the JSON snapshot
  and would double the file size with noise.
- `README.md` per project lists the project name and description, the
  statuses with categories, the task types, the milestones with target
  dates, and a table of all tasks (`ID | Status | Priority | Title`) in
  rank order, linking each ID to its file with a relative link
  (`[MOD-1](MOD-1.md)`). This is my call: it gives an agent one file to
  read for the shape of a project.
- With `--project`, `parent`, `children`, and `related` keep every ID
  even when it points at a project that was not exported. The IDs are
  facts about the task; the reader can resolve them later.
- Files are written with mode 0600 like the JSON export; the exit
  message is `exported N tasks to DIR` (or `{"exported": DIR, "tasks":
  N}` with `--json`).
- Rendering lives in a new package `internal/export/markdown` (pure
  functions from `model.Snapshot` to file paths and contents) so it is
  unit tested without a server, and the cobra command only does I/O.

### 4.6 Documentation and plan hygiene

- Main design section 5: mark backup and launchd as shipped in slice 1
  and move webhook delivery to slice 4. Section 4.13: add one sentence
  that delivery is deferred and the table is written today.
- Main design 4.9 and web design 4.3: add a pointer here for drag and
  drop.
- `README.md` and `deploy/README.md`: document the Markdown export and
  the `--project` flag where the JSON export is documented.
- `AGENTS.md` status line updated when the slice merges.

## 5. Left to the builder

- Exact dnd-kit versions, sensor configuration, and the styling of the
  overlay and insertion line beyond "2 px line, source row dimmed".
- How component tests provide `matchMedia` (jsdom has none; a stub
  returning `pointer: fine` is expected). Playwright's Chromium reports
  a fine pointer by default.
- How `TaskList` exposes neighbor display IDs to the drop handler (it
  already computes them for `Alt+↑/↓`).
- The order of operations inside `UpdateTask` beyond "fields first,
  then rank, same transaction".
- The YAML emitter: a small hand-written one with `strconv.Quote`-style
  escaping is acceptable; a dependency is not required.
- Markdown table escaping in the project `README.md` (pipes in titles).
- Test selection: unit tests for the rendering package, store tests for
  `UpdateTask` with position, component tests for the three drop cases
  with dnd-kit's test utilities or by driving the handlers directly, and
  one Playwright flow that drags a task into another priority group and
  checks both the chip and the order.
