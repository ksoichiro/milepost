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
- `truncated`: more commits exist behind the last one. The screen says
  "Older history hidden". `limit` defaults to 300 and is at most 1000. There
  is no paging: a cursor over topological order would need its own design,
  and the newest few hundred commits cover the open branches.
- `branches`: labels, as `ProjectBranch` rows (the list type, `base` unset):
  every local branch including `main` (merge judged as in the list, except
  for `main`), and recorded branches whose git branch is gone but whose
  recorded SHA is among `commits` (`exists=false`, judged from that SHA). The
  whole call is bounded by the 30 second limit of a list page; labels left
  unjudged when it runs out say so in their merge error.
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
- Clicking a row with a task opens the first task; the task IDs are links.
- `?branch=<name>` marks the row of that branch's tip and scrolls to it. When
  the branch is not in the graph, the screen says so.
- Phone width: three lanes at full width, the fourth and later are squeezed
  into thin lines next to them. No virtual scrolling: 300 rows render fine,
  and the limit keeps it that way.

## 3. Not done

- Paging or "load older" for the graph.
- Remote branches (`origin/*`) in the graph.
- The graph in the CLI or MCP.
