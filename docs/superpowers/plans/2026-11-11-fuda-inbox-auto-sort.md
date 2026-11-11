# Automatic inbox sorting (inbox slice 4)

Implements section 5.4 of
[the inbox design](../specs/2026-11-11-fuda-inbox-design.md): the server
sorts inbox tasks on its own once the owner stopped editing them. The sort
run, `inbox_sorts` and the application of a result come from slice 3
([plan](2026-11-11-fuda-inbox-sorting.md)). This slice adds when a run starts
and the settings for it.

## Decisions for this slice

- **A second starter, not a change to `AutoStarter`.** `SortAutoStarter`
  has the same shape and the same 30 s `Run`, and reads the same
  `auto_start_limit`. Two starters count their own limit, so Refine's runs
  never push sorts out of a tick (and the other way round).
- **`[sort] delay`** is config file and `FUDA_SORT_DELAY` only, default
  1 minute, at least 1 minute (the Refine minimum, longer than the tick). It
  is not in Preferences: it applies to one project.
- **Candidates** (`SortAutoStartCandidates`): tasks of the inbox project
  with `inbox_auto_sort` on, in a backlog category status, whose title and
  body were last edited (activity, else `created_at`) at or before
  now minus the delay, and
  - that no sort has touched, or whose newest sort succeeded and who has a
    title or body edit after that sort finished (the sort's own rewrite is
    written before it finishes, so it is not an edit);
  - and, when the task was moved into the inbox, that were edited after the
    move. A failed newest sort is not a candidate: failures are not retried
    automatically (the sign-in retry below is the one exception).
- **Backend choice** is Refine's automatic chain (`pickAuto`: the project's
  auto backend, then the stored fallbacks, skipping a backend at its usage
  limit). A run that hits the usage limit or a missing sign-in moves to the
  next backend and comments on the task, as Refine does.
- **Sign-in retry**: with no backend left, a sort that failed for want of a
  sign-in stays failed and is scheduled (`sign_in_retry_at`,
  `sign_in_since` on `inbox_sorts`). Every `SignInRetryInterval` the same
  row is reopened as running, until `SignInGiveUp` after the first failure.
  Reusing the row keeps the history from growing. Only the newest sort of a
  task is retried, so a manual "Sort" in between ends the wait.
- **"Sort automatically"** is `projects.inbox_auto_sort` (default on),
  next to "Move automatically" in the inbox settings.

## Tasks

- [x] **1. Config and model.** `[sort] delay`, `FUDA_SORT_DELAY`, default,
  minimum, tests in the style of the Refine delay. `InboxAutoSort` on the
  project, the update input, export and restore.
- [x] **2. Migration and store.** `00047_inbox_auto_sort.sql`.
  `SortAutoStartCandidates`, `SwitchInboxSortBackend`, the sign-in retry
  functions. Tests per rule above.
- [x] **3. Manager and starter.** `StartSortAuto`, `RetrySortAuto`, the
  backend switch and sign-in wait in `runSort`, `SortAutoStarter`, wiring in
  `server.go`.
- [x] **4. Web.** "Sort automatically" toggle in the inbox settings.
- [x] **5. Docs and checks.** README `[sort] delay`, OpenAPI, `make ci`,
  `make web-e2e`.
