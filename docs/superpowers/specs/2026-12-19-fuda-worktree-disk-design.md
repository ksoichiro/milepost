# Worktree disk screen

The disk fills up. Build output and caches (`.gradle/`, `node_modules/`) in
agent worktrees reach several GB each, and an `idle` session keeps its host
and its tree for up to 12 hours, so the automatic cleanup of stopped sessions
(`CleanStoppedWorktrees`) never touches it. The owner needs one place that
shows which worktree of which project holds the space and lets them free it.

## Decisions

- A new screen, "Disk", lists the worktrees of every project, largest first,
  with the free space of the data volume. It belongs to no project (like
  Preferences) and uses the 880px list width.
- Scope: every worktree that `git worktree list` reports for the `repo_path` of
  each project, including ones made by hand (`.worktrees/`) or by Claude Code.
  The main checkout (the first entry) is left out: it cannot be cleaned or
  removed from here. Directories under the worktree root that git does not know
  (leftovers of a removed worktree, usually empty) are listed as "not
  registered".
- Two operations per row: **Clean cache** (delete the ignored files, keep the
  worktree) and **Remove worktree**. Nothing runs automatically. Notifying on
  low space or pausing auto start is out of scope.
- Rows are matched to sessions by `worktree_path`, registered or not. A row with
  a session links to its task (ID and title) and shows the task status and the
  session state. A row without one says that there is no task.
- Every row with a branch says whether the branch's work is in main, because that
  decides if removing is safe. The state comes from git, judged against the local
  main and `origin/main`. A branch git calls not merged counts as merged by pull
  request when its tip is the recorded head of a merged one, because a squash
  leaves no trace in git. When git cannot tell, the row says unknown and never
  merged.
- Task and branch state are always in the row. What removing does is shown in the
  confirmation, so the list stays short and the owner reads it when it matters.
- Dirty worktrees (uncommitted or untracked files, the `git status --porcelain
  --ignore-submodules=none` test of `Remove`) are never removed from this
  screen. The remove is refused and the owner is told to commit or discard
  first. `RemoveForce` stays for sessions that never started. (Open question of
  the task, answered with its recommended option.)
- Sizes are the bytes of regular files, as `CleanIgnored` counts them. The
  ignored size comes from the same `git ls-files --others --ignored` listing.
- The server identifies the target by path and only acts on a path that a fresh
  listing contains, so the API cannot delete an arbitrary directory.

## Operations

| Row | Clean cache | Remove worktree |
| --- | --- | --- |
| Session `running`, `requires_action`, `starting` | refused (409) | refused (409) |
| Session `idle` | stops the host first (`stop`), then cleans | stops the host and finishes the task's sessions without merging (the Finish path) |
| Session `stopped`, `failed`, finished | cleans | Finish without merging |
| No session | cleans | `git worktree remove` (clean tree only), branch kept |
| Not registered | not offered | removes the directory only when it holds no file and its session, if any, is finished |

- Clean cache uses `CleanIgnored`. For a session it takes the same claims as
  `cleanWorktree` (`lockStart`, the auto merge claim, `lockResume`), copies the
  local files back with `CopyLocalFiles` and records `host/worktree_cleaned` on
  the session's timeline. Without a session the local files setting of the
  project is used, and nothing is recorded.
- Stopping the host of an idle session is a new operation, `POST
  /api/v1/agent-sessions/{sid}/stop`. It keeps the worktree, uses
  `stopAndWait` like Restart and Finish, clears a pending auto resume, and
  leaves the session `stopped`, so Continue resumes it. It answers 409 unless
  the session is idle.
- Remove for a row with a session that is not finished is the existing `POST
  /api/v1/tasks/{id}/finish` with an empty `merge` and `status` set to the task's
  current status, so finishing the sessions does not move the task to Done (the
  default of Finish). The screen starts that job and the usual completion toast
  reports it. A finished session whose worktree was kept (the finish found
  changes) has nothing left to finish, so its row uses `POST
  /api/v1/worktrees/remove` like a row without a session.

## API

- `GET /api/v1/worktrees`: `{free_bytes, total_bytes, worktrees: [...]}`. Each
  worktree has `path`, `project_prefix`, `branch`, `registered`, `size_bytes`,
  `ignored_bytes`, `dirty`, `can_clean`, `can_remove`, `blocked_reason`,
  `branch_state` (`merged`, `pr_merged`, `contained` for no commits outside main
  and no merge commit, `not_merged`, `unknown`, or empty without a branch) and
  `session` (`id`, `task_display_id`, `task_title`, `task_status`,
  `task_status_category`, `state`) or left out. Sorted by `size_bytes`
  descending.
- `POST /api/v1/worktrees/clean` with `{path}`: `{freed_bytes}`.
- `POST /api/v1/worktrees/remove` with `{path}`: for rows without a session.
  409 for a row with a session (use finish) or a dirty tree.
- `POST /api/v1/agent-sessions/{sid}/stop`: 204.

## How the owner uses it

When the disk is low, or a build says there is not enough space, open **Disk**:
press the Disk item in the Rail footer (above Preferences), or open the palette
and pick "Disk". On a phone, open the project menu and press
Disk (above Preferences), or use the same palette.

1. The top shows the free space of the data volume. Below, each worktree is a
   row, largest first: the path (shortened to the project and directory name),
   the project, the total size and how much of it is ignored files, whether it
   has uncommitted changes and whether the branch is merged. When a session owns
   it, press the task ID or title to open the task. The task status and the
   session state are next to it. Otherwise the row says "No task". The list reads the disk, so a screen with many
   worktrees can take a few seconds to fill.
2. **Clean cache** deletes only the ignored files (caches and build output). The
   branch, commits, tracked files, uncommitted changes and the local files
   setting stay, and a session can be continued afterwards (the next build
   starts cold). On an `idle` session it first ends the agent's host, so the
   session shows `stopped` until you send a message. The button is disabled
   while the agent works (`running`, `requires_action`, `starting`), with the
   reason in its title. It shows how much was freed.
3. **Remove worktree** opens a confirmation that names the path and says what is
   deleted, what happens to the branch and which sessions end. Nothing happens
   until you press Confirm remove. For a task's worktree it finishes all
   unfinished agent sessions of the task without merging, like Finish in the
   Agent tab: their worktrees go, the branch stays unless Finish finds it merged
   (then it is deleted, as from the Agent tab), the task keeps its status (the Agent tab's Finish would move it
   to Done). A worktree with uncommitted
   changes is not removed: the row says so, and you commit or discard the
   changes in the worktree first. Unregistered empty directories are removed
   without more questions.
4. When done, look at the free space at the top. There is nothing to save or
   close. Leave the screen as with any other.

It never changes a running agent's files, and it does not touch the main
checkout of a repository.
