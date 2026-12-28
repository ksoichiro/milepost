# fuda offline write queue

Status: design, 2026-11-08. This is the "Later" item of section 4.10 of the main
design and the "Offline write queue (slice 4)" non-goal of the web design. It
replaces "writes fail fast while offline" for task writes.

## 1. Goal

A phone in a tunnel or in airplane mode keeps working. Edits made to tasks
while the server cannot be reached are kept on the device, shown as queued, and
sent in order when the server answers again. A write that would overwrite a
change made elsewhere in the meantime is never applied silently: the owner sees
both versions and chooses. Nothing in the queue is dropped without the owner
saying so.

## 2. Decisions

- **When to build it.** Now. The owner asked for it, and the cases that matter
  are known: airplane mode and tunnels on the phone. Detection is the existing
  `isOnline()` (`navigator.onLine` is false in airplane mode, plus a
  network-level fetch failure for Tailscale being down). A long outage is not
  a precondition.
- **What is queued.** Task `PATCH` (every field, including the position that
  drag and drop sends), task move, task creation and comment creation. Not
  queued, still failing fast with the offline toast: image uploads (so a
  comment with images cannot be queued), comment edit and delete, labels,
  milestones, statuses, projects, settings, agent and refine actions, relation
  and pull request changes. Task deletion has no web UI, so there is nothing to
  queue.
- **Server side.** No new API. `PATCH /tasks/{id}` already takes
  `expected_updated_at` and answers 409 when it differs from the task's
  `updated_at`, with a detail that contains `was modified at` (the owner
  decided the compare-and-set belongs to this task; the existing body field is
  that compare-and-set, and MCP already uses it). The client recognises a stale
  edit by that status and phrase, and a server test pins the phrase. Moves and
  comments carry no precondition: a move is relative to neighbours and a
  comment is an append. A move whose anchor is gone fails with 404 or 422 and
  is shown as failed.
- **Where the queue lives.** An IndexedDB database `milepost-offline`, object store
  `writes`, auto-increment `seq`. It survives reloads and the app being killed
  while offline. The app asks for persistent storage
  (`navigator.storage.persist()`) so the browser does not evict it.

## 3. Queue entries

```
Entry (common) { seq, prefix, queuedAt, state, error?, maybeSent? }
  update  { taskId, patch, baseUpdatedAt, view }   // taskId is the display ID
  move    { taskId, move, view }
  create  { input }
  comment { taskId, body }
state: "pending" | "conflict" | "failed"
```

`view` is the optimistic change as the list and detail showed it (including the
rank a drop computed), kept so it can be shown again after a refetch.

## 4. Writing while offline

The task write hooks (`useUpdateTask`, `useMoveTask`, `useCreateTask`,
`useAddComment`) check `isOnline()` before sending. Offline, they:

1. apply the optimistic change as today and keep it (no rollback, no refetch),
2. append an entry, taking `baseUpdatedAt` from the cached detail or list row,
3. show a "Queued" toast instead of an error.

An offline-created task has no ID yet, so it cannot be a row of the task list.
It is shown above the list of its project as an unsent row instead (section 7),
and in the queue panel, until sent. (Until 2026-12-28 only the panel showed it,
which made a creation look like it had been lost.)

While entries exist, query results are overlaid: for a task whose cached
`updated_at` equals the `baseUpdatedAt` of its first entry, the entries' `view`
is applied on top of the fetched row, in `seq` order. The service worker serves
stale cached lists while offline and the lists poll, so without this a refetch
would erase the edit from the screen. If the server's `updated_at` differs, the
server's row is shown as is, because the entry will be a conflict.

## 5. Sending

A flush runs when the browser fires `online`, when the page becomes visible,
when the online state flips back (a request succeeded after a network error), on app start, from the panel's
"Send now", and every 15 seconds while an entry waits (a safety net when
the app thinks it is online). One tab flushes at a time (Web Locks, with a plain in-process guard
where the API is missing). Entries go out in `seq` order and:

- A successful `update` or `move` returns the task's new `updated_at`. Later
  entries for the same task use it as `expected_updated_at`, so a queue of
  several edits to one task does not conflict with itself.
- A network failure or a 5xx stops the flush and leaves the entry `pending`. A
  401 stops it too (the token prompt opens) and leaves the entry `pending`.
- A 409 for a stale edit marks the entry `conflict`. Another 4xx marks it
  `failed` with the server's message. Either way later entries for the same task
  wait (their order matters), and entries for other tasks go on.
- A `create` or `comment` that failed at the network level may have reached
  the server. Such an entry is flagged `maybeSent`; before it is sent again the
  client looks for it (a comment with the same text by this actor created after
  `queuedAt`, or a task with the same title created after `queuedAt` in the
  project) and drops the entry if it is there. This keeps a flaky connection
  from posting twice.
- A `conflict` whose current server values already equal the edit (it was
  applied but the answer was lost) is dropped as done.
- When a flush ends, task lists, the open task and the project list are
  refetched.

## 6. Conflicts and failures

The queue panel (section 7) shows `conflict` entries with a table of the
fields the edit touched: the owner's value next to the server's current value.
The choices:

1. **Use mine**: send the edit again with the server's current `updated_at`.
2. **Use the server's**: discard the entry.
3. **Decide later**: close the dialog; the entry stays.

A `failed` entry shows the server's message with **Retry** and **Discard**.
Discard (also offered for waiting entries) asks for confirmation and shows the text that would be lost (a body or a
comment can be long) so the owner can copy it first. Nothing is discarded
automatically, and a queue that cannot be read or written is reported instead of
ignored.

## 7. UI

- The top bar badge shows the queue next to the offline indicator: "Offline",
  "3 queued", or "1 needs attention" (conflict or failed). It opens the panel,
  a dialog listing every entry with its state and the actions above, and
  "Send now". On phones, the offline badge uses a crossed-out Wi-Fi icon,
  and the queue badge uses an upload icon and count. When attention is needed,
  it uses a warning triangle and the attention count. Accessible names retain
  the full text. Desktop badges keep their text.
- Unsent rows: every `create` entry of a project is shown above the project's
  task list, in queue order, with its title and "Not sent" while it waits or
  "Failed" when the server refused it. Where the task was created does not matter
  (the new task row, "Add to inbox", a child task, a prevention task).
  - They come from the queue alone. A filter, an AI search, an empty list, a
    list that cannot be loaded and a reload do not hide them.
  - Selecting one opens the panel, where Retry and Discard are.
  - They are buttons outside the list, not rows of it. They have no detail,
    checkbox, drag, field edit or agent start, `j` / `k` skip them, and the
    task count and the group counts leave them out.
  - A row goes away when its entry does (sent or discarded). After a flush the
    refetched list shows the real task.
  - "No tasks yet." is left out while an unsent row is on screen. The other
    empty messages stay, because they explain the filter.
- Task field editors, the new task row, drag and drop and the comment box stay
  enabled offline. The comment box disables Attach offline and notes how many
  comments wait.
- The parent picker stays disabled offline: it searches the server. Controls for writes that are not queued keep their disabled state and
  "offline" tooltip.

### How the owner uses it

1. **When.** An idea comes up on the phone in a tunnel. The owner opens the
   project and presses the "New task" button (`c` on a keyboard), or picks "Add
   to inbox" in the palette from any screen, and types a title.
2. **What they see.** A toast says the task is saved on this device. The task is
   at the top of the list of the project it was created in, marked "Not sent".
   For "Add to inbox" that is the Inbox's list, so it shows on opening the Inbox.
   It is still there after closing and reopening the app.
3. **What they can do with it.** Selecting the row opens "Queued changes", where
   it can be discarded. It cannot be opened, edited or moved before it is sent.
4. **When the connection is back.** Nothing to do: the task is sent within
   seconds and the unsent row is replaced by the real task, in the place the
   list's grouping gives it. A filter may hide the real task as it hides any
   other.
5. **When the server refuses it.** The row says "Failed". Selecting it shows the
   reason with Retry and Discard. Discard asks first and shows the text.

## 8. Tests

- Queue store: append, order, update, remove, reload (fake IndexedDB).
- Flush: ordering, `updated_at` chaining, stop on network error, conflict and
  failure blocking the same task only, `maybeSent` lookup, applied-conflict
  detection.
- Hooks: offline edit is queued and stays on screen across a refetch.
- Panel: conflict choices, retry, confirmed discard.
- Server: the stale-edit 409 detail keeps the phrase the client matches.
- Unsent rows: waiting and failed, only in their own project, with a filter and
  with an empty list, gone after sending and after discarding.
- E2E: go offline, edit, come back, see the change on the server. Create
  offline, reload, see the unsent row, come back, see one real task.
