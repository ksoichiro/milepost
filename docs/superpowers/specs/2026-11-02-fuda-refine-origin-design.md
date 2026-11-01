# fuda refine origin: read the remote default branch and related tasks

Status: approved in conversation on 2026-11-02. Refines the refine design
(`2026-10-25-fuda-refine-design.md`, 4.3 and 4.4) and the objection design
(`2026-10-30-fuda-refine-objection-design.md`), which win where this
document is silent.

## 1. Intent

Refine used to read the project's main checkout as it was. Two things made
objections wrong or hard to judge:

- The local `main` can be many commits behind `origin/main`, so documents
  and code that already exist on the remote are invisible.
- The prompt carries only the task's title, body and comments. A task that
  points at code in an unmerged pull request, recorded on a related task,
  gives the AI no way to know that.

## 2. Decisions

### 2.1 What refine reads

Before each run the manager takes a snapshot of the repository:

1. `git fetch origin` in `repo_path` (30 second limit), serialized per
   repository so runs on the same repository do not fetch at once.
2. The commit is `origin/HEAD`. The default branch is read from
   `origin/HEAD`, with no per-project setting.
3. `git archive <commit>` is extracted into a fresh temporary directory,
   which becomes the working directory of `claude -p`. The main checkout is
   never touched and the temporary directory has no `.git`. It is removed
   when the run ends.

`git archive` was chosen over `git worktree add` because it writes nothing
into the repository (no worktree metadata to prune after a crash, no locks
shared with other runs), needs only `RemoveAll` to clean up, and keeps the
confinement of design 4.3 simple. Git-ignored local files are not part of
the snapshot, which is what refine should read anyway.

### 2.2 Fallbacks

Refine never fails because of this step. Each case reads something else and
adds a warning:

| case | read | warning |
|---|---|---|
| fetch fails (offline, no remote) | local `HEAD` | could not fetch origin |
| `origin/HEAD` does not resolve | local `HEAD` | no origin default branch |
| `repo_path` is not a git repository, or archive fails | the directory as it is | could not snapshot |

### 2.3 Where the warning and the commit appear

- The warning is a `> Note:` line at the end of the proposal comment.
- When the proposal has an objection, the server appends
  `Checked against <ref> at <short SHA>.` to its reason as a last sentence. The reference is
  `origin/<default branch>` or `HEAD`. With no snapshot (the last row of the
  table) nothing is appended.
- No new column: the warning lives only in the proposal comment.

### 2.4 Related tasks in the prompt

The prompt lists the tasks directly linked to the task: related links, the
parent and the children. Each entry has its display ID, title, status name,
how it is linked, and its recorded pull requests with their state (`open`,
`draft`, `merged`, `closed` or `unknown`). Bodies and comments are not
passed. At most 20 tasks, 5 pull requests each, titles cut to 200 bytes.

New prompt rule (only with a repository): a related task whose pull request
is not merged may hold code the task talks about. When the repository lacks
it, the objection says that the code is in that pull request instead of
claiming it does not exist. The related task text is data from an untrusted
source, like the task text.

## 3. Out of scope

- Reading the head commit of related pull requests.
- Making agents link tasks (separate task).

## 4. Completion

- Refine reads the latest remote default branch whatever the local `main`
  or the checked-out branch is.
- Related tasks and their pull request states are in the prompt.
- An objection says which commit was read.
- A failed fetch falls back to local `HEAD` and the owner sees the warning
  in the proposal comment.
