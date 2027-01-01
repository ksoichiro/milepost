# fuda merged review: sampling what was merged, and turning problems into fixes

Status: decided on 2026-11-23. Builds on the project branches design
(`2026-11-08-fuda-project-branches-design.md`), the branch graph design
(`2026-11-11-fuda-branch-graph-design.md`), and the instruction merge guard
(`2026-11-18-fuda-instruction-merge-guard-design.md`). It is the check that
comes after the merge, and the gated auto-merge design
(`2026-11-23-fuda-gated-auto-merge-design.md`) relies on it. Those documents
win where this one is silent. This document decides the design only. The
implementation is split into the tasks in section 6.

## 1. Intent

Reviewing every change before it merges does not scale when agents write most
of the code. The alternative is to let changes merge and to look at a sample
of the history afterwards, every day. A problem that repeats is fixed in the
environment (a lint rule, a test, an instruction), not in the one change. A
problem that happens once is left alone.

fuda has no screen for this. The Branches screen shows branches and the commit
graph, but nothing lets the owner ask "what was merged yesterday", mark each
change as fine or not, and register a prevention task for the ones that are
not.

This works whatever path the merge took: "Merge and finish" (`pr` or
`local-merge`), or an agent running `git merge --no-ff` by itself.

## 2. Decisions

1. **One row per merge commit on `main`, grouped by merge date.** A branch per
   row would repeat a task that has several branches. A task per row would
   miss merges that did not go through fuda. The merge commit is the one thing
   every path leaves behind, and the branch graph already maps it to a task
   and a pull request.
2. **Show all of them, riskiest first, and let the owner mark each one.** There
   is no random draw and no top N for now. A day's merges are few enough to
   scan. The order is what makes a later "only the top N" cheap to add.
   Amended on 2026-12-01: merges the owner made with Merge or Merge and finish
   are left out by default, because the owner looked at them before merging.
   Marking them was an OK click with nothing to check, and it buried the
   merges nobody looked at. Section 8 has the details.
3. **Marking a change "problem" offers a prevention task draft and a revert
   command, and does neither by itself.** fuda does not run `git revert` and
   does not create a revert branch. The owner or an agent runs the command.
4. **The view lives on the Branches screen** as a third view, "Merged", next to
   "List" and "Graph" (`?view=merged`). The merge-to-task mapping, the git
   access to the project's `repo_path`, and the Rail and command palette
   entries are all there already.

Why no revert from fuda: the branches design leaves writes to branches out of
scope, the branch tracking design forbids actions that dirty the checkout of
`main`, and on the `pr` path `main` moves on GitHub and fuda never pushes. A
revert branch can be added later as its own task if the command turns out to
be too much work by hand.

## 3. Data and API

### 3.1 Listing

`GET /api/v1/projects/{prefix}/merged?from=<date>&to=<date>` returns
`MergedList`:

- `repo_path`, `error` (a note, the response stays 200, as in the list and the
  graph).
- `from`, `to`: the range actually used, as dates in the server's time zone.
  The range is inclusive of both days. The default is the last 7 days, today included, the same period the
  unreviewed badge counts (so opening the view from the badge lists what it
  counts), and the
  screen sends the shortcuts "Today", "Yesterday", "Last 7 days" and a picked
  date as plain `from` and `to`.
- `items`: one `MergedItem` per merge commit.

A merge commit is a commit on the first-parent line of `main` that has two or
more parents and a committer date inside the range. One `git log --first-parent
--merges main --since --until` reads them, limited to 5 seconds like every
other git command. Commits with a single parent (squash, rebase, fast-forward)
are not merge commits and are not listed, as in the graph, where they look
like a branch that stops at its tip. The limits of this are in section 7.

A `MergedItem` has:

- `sha`, `subject`, `merged_at` (the commit time, which the store does not
  keep and git provides).
- `tasks` and `pull_requests`, resolved with the same code as the graph
  commits (`#N` in the subject, the recorded merge commit, the recorded
  branch). No task is a valid state and the screen writes "No task".
- `branch`: the merged branch name from the subject
  (`Merge pull request #N from o/name`, `Merge branch 'name'`), empty when it
  cannot be read.
- `diff`: `files`, `additions`, `deletions` from `git diff --shortstat
  <sha>^1..<sha>`.
- `kinds`: the classes of the changed files (3.2).
- `instruction_files`: the changed paths that match the project's instruction
  globs, so the screen can name them.
- `risk`: the sort key (3.3). Returned so the order is the same for every
  client.
- `review`: the saved mark (4), or unset.
- `revert_command`: `git revert -m 1 <sha>`, built on the server so that the
  CLI and the screen print the same string.

The changed files come from one `git diff --name-only <sha>^1..<sha>` per
commit. A day has few merges, so this is not batched.

### 3.2 Kinds

Each changed file is put in exactly one class by the first rule that matches:

1. `instruction`: matches the instruction globs of the merge guard. The
   function that guard uses is reused, not copied, so the two never disagree.
2. `docs`: under `docs/`, or a `*.md` file.
3. `web`: under `web/`.
4. `go`: a `*.go` file or `go.mod` and `go.sum`.
5. `other`.

`kinds` is the set of classes present, in this order. "Docs only" on the
screen is `kinds == [docs]`. The rules are a plain function with a table test,
not a configuration, because fuda tracks its own layout here. A project with
another layout gets `other` for everything, which is harmless.

### 3.3 Risk order

The default order is by `risk`, highest first, then by `merged_at`, newest
first. `risk` is a tuple compared in this order:

1. any `instruction` class file (a change to what agents are told)
2. no task (nobody recorded why it was made)
3. larger `additions + deletions`
4. not docs only

The first three are the order in the intent: instruction files, big diffs, no
task. They are stored as a comparison, not a score, so that nobody has to tune
weights. A reviewed item keeps its place and gets a dimmed look, so marking
does not make the list jump under the cursor. A switch hides reviewed items. A row the gated auto-merge made carries an "auto-merged" chip (the merge commit is stored in `auto_merges` when the merge is done), and a second switch, "Auto-merged only", shows just those rows. Neither changes the risk order.

## 4. Review mark

The mark is saved in a new table `merge_reviews`:

- `project_id`, `merge_commit` (the full SHA), primary key on both.
- `verdict`: `ok` or `problem`.
- `note`: free text, optional. What went wrong, in the owner's words.
- `actor`, `created_at`, `updated_at`.

It is keyed by the merge commit, not by a task or a branch, because that is
the unit that is listed and because a merge with no task has to be markable.
The row is written by `PUT /api/v1/projects/{prefix}/merged/{sha}/review` and
removed by `DELETE` on the same path, so a mark can be undone. The store
checks that the SHA is a merge commit of the project's repository before it
writes, and answers `ErrNotFound` otherwise. The SHA may be abbreviated, and
the full SHA is stored. Writes carry the actor like every other write and log
the events `merge_review.set` and `merge_review.removed`. Removing a mark that
is not there is not an error.

**Export and restore.** The marks are part of the JSON export, under
`merge_reviews` of each project (the merge commit and the fields of the mark).
The key is left out when a project has no mark, so snapshots written before
marks existed still import, and the snapshot version stays the same. Restore
checks that each merge commit looks like a SHA, that the verdict is `ok` or
`problem`, and that no merge commit is marked twice in a project. It does not
ask git whether the commit exists, since the repository may not be there yet.

A mark does not change a task. In particular "problem" does not reopen it.
The task status is the owner's decision and stays separate.

## 5. Screen and actions

The "Merged" view has a date control (Today, Yesterday, Last 7 days, and a
date picker), a switch that hides reviewed items, and the list. When the range
covers more than one day, the rows are grouped under a date heading. A row
shows:

- merge time, task (display ID and title, or "No task"), branch or `#N`;
- the short commit hash (click to copy the full hash) and the merge commit
  subject, so a merge with no task and no branch can still be found in git;
- the diff size, for example `12 files +340 -58`;
- chips for the kinds, with the instruction chip in the warning colour;
- the mark, with two buttons, "OK" and "Problem".

"Problem" saves the mark and opens a small panel with:

- a note field,
- "Create prevention task", which opens the new task form in the same project
  with the draft below filled in. The owner edits it and saves. Nothing is
  created before that.
- "Copy revert command", which copies `revert_command`.
- "Mark only", which closes the panel. This is the way to record a one-off
  problem without making a task, as the intent asks for.

The draft of the prevention task:

- Title: a prefix that says what it is (`Prevent: `) and the subject of the
  original task, or the merge subject when there is no task.
- Body: the merge commit SHA, the branch, the changed files grouped by kind,
  the original task as a link when there is one, the note, and a heading
  "What should have caught this" left for the owner to fill in (lint, test,
  type, instruction).
- Related: the original task, through the same relation the create form
  already offers.

Language of the draft follows the project's `refine_language`, as for other
tasks.

The server builds the draft, so that a later CLI prints the same text:
`GET /api/v1/projects/{prefix}/merged/{sha}/prevention-draft?note=<note>`
returns `title`, `body` and `related_to` (display IDs) and creates nothing.
The form saves it with the task create endpoint, passing `related_to`. The
note comes from the panel and may not be saved yet, so it is a parameter, and
opening the form also saves it on the mark. The draft is written without a
model: its fixed wording exists in English and Japanese, and any other
`refine_language` gets English.

Row actions are keyboard reachable and the view has a phone layout, as the
other Branches views do. The Rail and the command palette already open
Branches, so they get one more entry ("Merged") that opens the view.

## 6. Implementation tasks

These are separate fuda tasks. Each is mergeable on its own, in this order.

1. **API and data**: `internal/model` types, `internal/store` listing from git,
   kinds and risk, the Huma endpoint, `web/openapi.json`. Tests with a
   throwaway git repository that has `--no-ff` merges, a squash merge, a merge
   with no task, an instruction file change, and a range boundary.
2. **Merged view**: the third view, date control, grouped list, kind chips,
   reviewed switch, URL state, phone layout, Rail and palette entry. It shows
   no mark yet.
3. **Review mark storage and endpoints**: migration for `merge_reviews`, store,
   `PUT` and `DELETE`, and the OK and Problem buttons with the note panel.
4. **Prevention task draft and revert command**: the draft builder, the
   create form with prefilled fields and the related task, and the copy
   button. A CLI `fuda merged` that prints the same list can follow if wanted.

Out of scope and left as separate candidates: recording `make ci`,
`make web-e2e` and manual check results in fuda as structured data and showing
them as a column (after the verification skill can record them), and a revert
branch created by fuda.

## 7. Limits and edge cases

- Squash and rebase merges leave no merge commit, so they do not appear. The
  `pr` path of this project uses merge commits, and so does `local-merge`. If a
  project switches to squash, the view needs the first-parent commits instead
  of the merge commits, and that is a later change to the listing only.
- A merge commit after a force push to `main` can vanish from the history. A
  mark for it stays in the table and is never shown. That is acceptable, and
  no cleanup is done.
- The time is the committer date of the merge commit. A merge made on a laptop
  with a wrong clock lands on the wrong day. This is not corrected.
- Projects whose `repo_path` is missing or is not a git repository return the
  `error` note and no items, as the other Branches views do.
- A very large merge (thousands of files) is shown with its `--shortstat`
  numbers and the file kinds. The file list is not shown on the row, only in
  the draft body, and capped at 200 paths with a "and N more" line.
- A project can turn the review off with `merged_review_enabled` (default on,
  `fuda project update --merged-review=false`). Off, the Rail, project menu,
  palette and Branches switch hide the Merged entries, the project list returns
  `unreviewed_merged_count` 0 and skips the git read for it. The Merged
  endpoints still answer, and existing marks stay. It is for projects that
  commit to main outside fuda, where nothing needs review.

## 8. Only what the owner did not look at (2026-12-01)

The list and the unreviewed badge used to count every merge commit. Most rows
were merges the owner made with Merge or Merge and finish after reading the
change, so the review was an OK click with nothing to check, and the merges that
nobody looked at were hard to find. Top-N sampling would not fix that, since
owner merges can still fill the top N.

- When the finish or merge job merges a pull request or branch, it records the
  merge commit in `owner_merges` (project, merge commit, time), like
  `auto_merges`. It is best effort: a commit that cannot be read leaves the row
  in the review list. The table is part of the JSON export (`owner_merges` of
  each project, left out when empty).
- `MergedItem.owner_merged` is true for those rows, and `review_reasons` says
  why any other row needs a look, in this order: `auto_merged` or
  `outside_finish` (the path it took, one of the two), `no_task`,
  `instruction`. An owner merge has no reasons.
- `unreviewed_merged_count` and the Unreviewed counter of the view count merges
  that have neither a mark nor `owner_merged`. The view hides owner merges
  unless "Show owner-merged" is on (`show_owner_merged=1`). A mark can still be
  put on any row.
- `BranchMerge.owner_merged` is filled like `review`, and the Branches views
  show "Owner merged" instead of "Not reviewed" for such a merge.
- A merge made before this change has no record and counts as outside Merge
  and finish. The 7 day window means this fades in a week.
- Not done: "Verification is skip or has no result" is not a reason, because
  verification results are not stored as structured data (section 6).

## 9. The count does not read git on every list (2027-01-01)

The project list read the merges of every project on each call. With the
repositories on a runner, each read is a `git.read.merged_shas` job, and a job
row stays for 7 days, so the job table grew with the number of calls.

- The server keeps the merge commits of each project in memory for one minute.
  A new merge shows in `unreviewed_merged_count` at most that much later.
- Only the commits are kept. Marks and `owner_merges` are read from the
  database on each call, so a mark changes the count at once.
- What is kept is not used when the day changes, or when the repository moves to
  another path or runner.
- Calls at the same time share one read. A read goes on when its caller leaves,
  so a page that reloads does not start another one.
- A failed read counts as 0, as before, and is tried again after 15 seconds.
- The Merged view itself is not cached. It can list a merge that the badge does
  not count yet.
