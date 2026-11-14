# fuda branch graph: the commit graph on the Branches screen

Status: decided on 2026-11-11. Builds on the project branches design
(`2026-11-08-fuda-project-branches-design.md`), whose "Not done" item
"Commit graph drawing" this covers. That document wins where this one is
silent.

## 1. Intent

The branch list answers "which branches are there and are they merged", one
row per branch. It cannot show how branches fork and join, which is what the
owner looks at in a git client. The base of a list row is a per-branch guess
(2.2 of the branches design), so the rows do not add up to one consistent
tree and are not used for drawing. A git client draws from the parent links of
the commits (the DAG) and puts branch names on commits as labels. Everything
needed for that is in the repository.

## 2. Decisions

- The Branches screen gets a "List" / "Graph" switch (two buttons in the
  header, `?view=graph` in the URL). The list stays the default and is not
  changed.
- Squash, rebase and fast-forward merges look like a branch that leaves
  `main` and stops at its tip, as in a git client. No guess is added. The
  merge state of the existing judgement is shown on the label instead.

### 2.1 Data and API

`GET /api/v1/projects/{prefix}/branches/graph?limit=N` returns `BranchGraph`:

- `repo_path`, `error` (a note, the response stays 200, as in the list).
- `commits`: `sha`, `parents` (full SHAs), `subject`, `committed_at`, in
  `git log --branches --topo-order` order (newest first). One git command
  reads them, limited to 5 seconds like every other git command.
- `truncated`: more commits exist behind the last one. `limit` defaults to
  300 and is at most 3000. "Load older" on the screen asks again with 300
  more. It reads the newer commits again instead of continuing behind a
  cursor: the lanes are laid out over all rows anyway, and one `git log` of a
  few thousand commits is cheap. Refs that moved in between therefore never
  leave a gap.
- `web_url`: the web address of the repository, from `git remote get-url
  origin` (`git@host:o/r.git` and `https://host/o/r.git` both become
  `https://host/o/r`). Empty when there is no `origin`.
- `branches`: labels, as `ProjectBranch` rows (the list type, `base` unset):
  every local branch including `main` (merge judged as in the list, except
  for `main`), and recorded branches whose git branch is gone but whose
  recorded SHA is among `commits` (`exists=false`, judged from that SHA). The
  whole call is bounded by the 30 second limit of a list page; labels left
  unjudged when it runs out say so in their merge error.
- `tags`: `name` and `sha` of every Git tag, read with one `git for-each-ref
  refs/tags/` (the same 5 second limit; a failure is the `error` note). An
  annotated tag carries the SHA of the commit behind the tag object. Tags are
  not commits of their own: the graph still comes from `--branches` only, so a
  tag on a commit no local branch reaches, or older than the loaded commits,
  is not drawn. The release tags sit on `main`, which is what the screen is for.
- Each commit also has `tasks` and `pull_requests`, read from what fuda
  recorded, so the merge commits that make up most of a history point at
  their task:
  - `#123` in the subject that matches a pull request recorded on a task of
    the project gives that pull request (its recorded URL) and its task.
  - "Merge pull request #123 from owner/name" and "Merge branch 'name'"
    give the tasks that recorded branch `name`.
  - A commit that is the recorded merge commit of a branch gives its tasks.
  A task already shown by a label on the same commit is not repeated.
- `unplaced`: recorded branches whose git branch is gone and whose commit is
  not among `commits` (older, or no SHA recorded). Only name and tasks, the
  merge state is not judged, because there can be hundreds of them. The
  screen lists them under the graph, collapsed.

The CLI and MCP do not get the graph: it is a picture.

### 2.2 Layout

Lanes are assigned in the browser by a pure function over `commits`, with
unit tests. Each lane holds the commit it waits for. A commit takes the first
lane waiting for it (others waiting for it end there), else the first free
lane. Its first parent continues its lane; other parents join a lane already
waiting for them or take a free one. Lane 0 starts out waiting for the tip of
`main`, so `main` runs down the left edge. Parents outside the window run to
the bottom.

### 2.3 Screen

- One row per commit: an SVG cell with the lines and the dot, then the short
  SHA, the subject (one line, cut), the labels and the relative time.
- A label shows the branch name, the merge state (Merged and Pushed in green,
  Branch in yellow, Deleted for a gone branch) and the task display IDs with
  titles. `main` shows only its name.
- Tags are drawn after the branch labels of their commit, as a rounded chip
  with the tag name only (no merge state, no tasks), so they differ from the
  branch labels. A commit with several tags shows all of them.
- Under the labels, a row lists the tasks of its commit (2.1).
- `#123` in a subject links to the pull request: the recorded URL when fuda
  knows it, else `<web_url>/pull/123`, else plain text.
- Clicking a row with a task opens the first task; the task IDs are links.
- `?branch=<name>` marks the row of that branch's tip and scrolls to it. When
  the branch is not in the graph, or its tip is older than the loaded
  commits, the screen says so.
- "Load older" under the last row while `truncated` and below the limit.
  The loaded rows stay on screen while the next request runs.
- Lanes beyond the tenth are squeezed into thin lines next to the others,
  as older history can leave twenty or more lines open. On a phone this
  starts after the third lane, and the lanes are narrower. No virtual scrolling: a few thousand plain
  rows render fine, and the limit keeps it that way.

## 3. Not done

- More than 3000 commits, or virtual scrolling.
- Remote branches (`origin/*`) in the graph.
- The graph in the CLI or MCP.
