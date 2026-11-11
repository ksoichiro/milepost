# Branch graph on the Branches screen

Implements [the branch graph design](../specs/2026-11-11-fuda-branch-graph-design.md).

## Tasks

- [x] **1. Git read.** `gitstate.Grapher` with `Graph(ctx, repo, limit)`:
  one `git log --branches --topo-order` for `limit+1` commits (SHA, parents,
  commit time, subject), the local refs and the worktrees. Tests against a
  throwaway repository: order and parents of a merge, `truncated`, no
  `repo_path`, a repository without commits.
- [x] **2. Store and API.** `Store.ProjectBranchGraph(ctx, prefix, limit)`
  builds labels (local branches judged, `main` not judged, gone recorded
  branches placed when their SHA is in the window) and `unplaced`, bounded by
  `gitstate.ListDeadline`. `GET /api/v1/projects/{prefix}/branches/graph`,
  client method, OpenAPI regenerated. Tests with a fake Grapher in the store
  and through the API (limit bounds, unknown project).
- [x] **3. Lane layout.** `web/src/features/branches/graphLayout.ts`, a pure
  function from commits to rows of lanes and edges. Unit tests: linear
  history, a feature branch forking and merging, two branches converging on
  one parent, a parent outside the window, `main` on lane 0.
- [x] **4. Graph view.** List / Graph switch (`?view=graph`), `BranchGraph`
  component with SVG rows, labels, row click, `?branch=` highlight and
  scroll, unplaced branches, phone lane squeeze. Component tests with MSW,
  an e2e step, a look at the preview on desktop and phone widths.
- [x] **5. Tasks and pull requests on commits.** `Graph` also returns the
  `origin` web URL (`webURL`, unit-tested normalisation). The store matches
  `#N` in subjects with the project's recorded pull requests, merge subjects
  with recorded branch names, and commit SHAs with recorded merge commits,
  and fills `tasks` and `pull_requests` per commit, skipping tasks already on
  a label of that commit. Store tests for each rule and the dedupe.
- [ ] **6. Links and Load older on the screen.** `#N` in subjects becomes a
  link (recorded URL, else `web_url`), commit tasks show under the labels and
  count for the row click. `useBranchGraph(prefix, limit)` keeps the previous
  data while loading; "Load older" adds 300 up to 3000. A highlighted branch
  whose tip is not loaded says so. Component tests, e2e unchanged.
