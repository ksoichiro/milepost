# fuda agent sessions: running Claude Code agents inside fuda

Date: 2026-10-31. Status: implemented (approved by the owner on 2026-10-31).

Extends the main design (`2026-10-24-fuda-design.md`), the web design
(`2026-10-24-fuda-web-design.md`), the preview design
(`2026-10-25-fuda-preview-design.md`) and the pull requests design
(`2026-10-30-fuda-pull-requests-design.md`). Those documents still apply
unless this one says otherwise.

Chats about a single task are described in `2026-11-03-fuda-task-ask-design.md`.

## 1. Intent

Today the owner hands a task to an agent with "Start in Paseo" and then
works in two apps. Paseo shows the conversation and fuda shows the task.
The owner switches between them all day, and the closing steps are
messages typed to the agent:

1. The agent opens a PR and asks the owner to merge it, because the
   auto mode classifier will not let it merge a PR without an approving
   review, and a personal repository has no second reviewer.
2. The owner opens GitHub and merges.
3. The owner tells the agent "merged", and the agent moves the fuda
   task to Done.
4. The owner watches that happen, then archives the Paseo workspace by
   hand.

Only step 2 needs the owner's judgement. The rest is relaying and
cleaning up.

During the work the owner steps in when the agent asks something: a
design question, a choice between subagent and inline implementation,
an approval that auto mode refused (an `rm -rf` of scratch files, a
command outside the sandbox), or a request to check the preview and give
feedback. Questions come both as AskUserQuestion choices and as plain
text that ends the turn.

This design moves the agent into fuda. The task detail gets an "Agent"
tab with the conversation, the input box, approvals and questions, the
preview link, the worktree path, the changed files, and one "Merge and
finish" button that merges the PR, moves the task to Done, stops the
agent and removes the worktree. The task list shows which tasks are
working, waiting for an approval, or waiting for the owner.

The owner's reason (2026-10-30): with the agent inside
fuda the flow gets much smoother, task status can follow the agent, and
the responsive web UI already covers the phone, so losing the Paseo
mobile app is not a blocker.

Feasibility was checked with throwaway spikes on 2026-10-30 and
2026-10-31 (section 7).

## 2. Goals, non-goals, anti-goals

### Goals (stage 1, this design and its plan)

- Start a Claude Code agent on a task from fuda, in a new git worktree of
  the project's repository, with the owner's normal Claude Code setup
  (CLAUDE.md, plugins, MCP servers, hooks, auto mode).
- Read the conversation in the task detail while it runs, and after the
  task is finished.
- Send a message at any time. A message sent while the agent works is
  taken in at its next step (steer), as checked in section 7.
- Answer permission prompts and AskUserQuestion questions in fuda.
- Interrupt the agent.
- See at a glance, in the task list, which tasks have an agent working,
  waiting for an approval or answer, or waiting for the owner's turn.
- Open the worktree's preview, copy the worktree path, and see the list
  of changed files.
- Merge the PR and finish the task with one button.
- Continue a conversation later, also after the task was finished and
  its worktree removed, and start a fresh conversation on the same task.
- Work the same from a desktop browser and the phone.
- Keep agents running when the fuda server restarts (`make deploy`).

### Later stages (not in this plan, recorded so stage 1 does not block them)

- A file viewer: open files named in the conversation (a design document
  to review, for example) inside fuda. Done: `2026-11-08-fuda-agent-file-viewer-design.md`.
- A list of sessions across projects. The API exists
  (`/api/v1/agent-sessions/attention`), the UI does not. Next candidate.
- Notifications when an agent needs the owner. Done: open tabs in
  `2026-10-31-fuda-agent-notifications-design.md`, Web Push for the PWA in
  `2026-11-01-fuda-web-push-design.md`.
- A terminal in fuda. Done: `2027-01-02-milepost-terminal-design.md`.
- "Always allow" answers that write permission rules.
- Sessions in the JSON export.
- Other agents (Codex and others).

### Non-goals

- Replacing Paseo now. This was the stage 1 stance. The owner later decided
  to remove the Paseo integration ("Start in Paseo", its API, settings and
  the `PASEO_AGENT_ID` handling), and it is gone. The Paseo launch design and
  plan were deleted with it. Git history has them if they are ever needed.
- Running agents on other machines. (No longer a non-goal, designed in
  [remote runner](2026-12-27-milepost-remote-runner-design.md). This document stays
  valid for sessions on the server's own machine.)
- Editing or deleting past messages. (Editing the last one and redoing from
  there came later: `2026-11-08-fuda-agent-rewind-design.md`.)
- Deploying (`make deploy`) from fuda.
- Recovering a session whose host process died together with its claude
  process mid-turn, beyond resuming the conversation (section 4.7).

### Anti-goals

- Anything that bills beyond the owner's Claude Max subscription. Agents
  run on the claude.ai sign-in (section 3), never with an API key.
- A fuda restart that kills running agents.
- Losing a conversation when the worktree is removed.
- A finishing flow that needs more steps than today's "merge on GitHub,
  tell the agent, archive the workspace".
- Merging anything the owner did not explicitly ask to merge.
- Writing task IDs into the tracked repository (main design 4.12):
  branch names and commits stay free of them. The worktree directory is
  named after the task (4.5): it stays on this machine.

## 3. Constraints

- The fuda server runs as a launchd user agent and is restarted with
  `launchctl kickstart -k` (`make restart`, `make deploy`). launchd kills
  the job's process group on restart, so anything that must survive is
  started in its own session (`Setsid`), as `internal/preview/start.go`
  already does. Verified in section 7.
- launchd's environment is not a login shell. The `PATH` lacks mise
  shims and `~/go/bin` (known from the Paseo and plugin work). An agent
  needs the same tools as a terminal session.
- `claude` signs in with claude.ai (`claude auth status`:
  `authMethod: claude.ai`, `subscriptionType: max`), and no
  `ANTHROPIC_API_KEY` is set. Usage counts against the Max plan.
  `rate_limit_event` reports `overageStatus: rejected`
  (`org_level_disabled`), so hitting the limit stops the agent instead of
  billing. `total_cost_usd` in results is an API-price estimate, not a
  charge. Refine already runs `claude -p` from the launchd server with
  this sign-in.
- Only `fuda server run` opens the SQLite file (AGENTS.md). Other fuda
  processes talk HTTP.
- The owner's Claude Code sandbox allows reads under
  the directory of the checkouts and `~/.paseo/worktrees` but not the rest
  of the home directory. The worktree root of fuda (4.5) has to be added
  to that list, as was done for Paseo.
- fuda may become open source. Nothing may depend on the owner's personal
  git settings, such as a global ignore of `.worktrees/`.
- Endpoints that run commands on the server's machine require a server token, as
  the Paseo endpoints do (Paseo launch design 4.6).
- The task detail pane is 420px wide on desktop today
  (`TaskListPage.module.css`). Agent replies are long and need more room.

## 4. Decisions

### 4.1 Pieces

```
browser ──HTTP/SSE──> fuda server ──SQLite
                         ^   |
              HTTP (host │   │ spawns with Setsid
              initiated) │   v
                      fuda agent host ──stdio (stream-json)──> claude -p
```

- **fuda server** owns the data, the HTTP API, the UI, worktree creation
  and removal, and GitHub calls.
- **fuda agent host** is a hidden subcommand of the same binary
  (`fuda agent host`). One host runs per live conversation. It owns the
  claude process's stdin and stdout, forwards events to the server, and
  takes commands from it. It never opens the database.
- **claude** runs in print mode with streaming JSON in and out.

All host to server traffic is started by the host (HTTP to the server's
listen address with the server token). A server restart therefore only
looks like a short network failure to the host, and the server needs no
way to find hosts again.

### 4.2 Data model

New table `agent_sessions`, one row per conversation. Project chats
(`docs/superpowers/specs/2026-11-02-fuda-project-chat-design.md`) extend it
with `kind`, `project_id`, a nullable `task_id` and `title`, and skip the
worktree parts.

| column | notes |
|---|---|
| id | ULID. Also the value of `FUDA_AGENT_ID` (4.11) |
| task_id | FK to tasks, `ON DELETE CASCADE` |
| claude_session_id | UUID passed to `--session-id`, used for `--resume` |
| worktree_path | absolute path |
| branch | current local branch of the worktree |
| model, effort, permission_mode | as chosen at start, empty for default |
| state | `starting`, `running`, `requires_action`, `idle`, `stopped`, `failed`, `finished` (4.6) |
| state_detail | short text for `failed` and `stopped` |
| host_pid | pid of the current host, 0 when none |
| host_seen_at | last time the host contacted the server |
| actor | who started it |
| created_at, updated_at, finished_at | |

New table `agent_events`, the stored conversation:

| column | notes |
|---|---|
| id | ULID |
| session_id | FK to agent_sessions, `ON DELETE CASCADE` |
| seq | integer assigned by the host, unique per session |
| source | `claude` (a stdout line), `owner` (a message, answer or command from fuda), `host` (start, exit, worktree recreated) |
| type | the event's `type`, plus `subtype` when present (`assistant`, `user`, `result/success`, `control_request/can_use_tool`, ...) |
| payload | the JSON line as text |
| created_at | |

Index on `(session_id, seq)`. The server ignores an event whose seq it
already has, so the host can resend after a failure.

A message payload may hold `fuda_ref` image blocks that name an image by
id. The images are files under the data dir, not rows. See
`2026-11-02-fuda-agent-images-design.md`.

What is stored (the host filters before sending):

- Kept: `system/init`, `assistant`, `user` (tool results and replayed
  user messages), `result/*`, `system/session_state_changed`,
  `control_request/*`, `control_response`, `system/task_*`, and anything
  unknown (so a new event type is not lost).
- Dropped: `system/thinking_tokens` and `system/ui_status`.
- `rate_limit_event` is sent by the host and stored by the server as the
  session's latest plan usage (`rate_limit`, `rate_limit_at`,
  `rate_limit_seq` on `agent_sessions`). Only those whose status is not
  `allowed` are also kept in `agent_events`. See
  `docs/superpowers/specs/2026-11-01-fuda-agent-usage-design.md` 4.2.
- A text block or tool result longer than 64 KiB keeps its first and last
  16 KiB with a marker between them. Thinking blocks are kept as they are
  (they are not shown, see 4.8).

The task list rows gain `agent_state` (computed, like `refine_pending`):
the badge state of the newest session of the task that is not
`finished`, or null. `TaskDetail` gains `agent_sessions` (newest first,
without events).

Activity rows and events follow the existing pattern:
`agent_session.started`, `agent_session.finished`. Individual messages
write no activity rows.

Sessions and events are not part of the JSON or Markdown export in
stage 1. The database backup covers them.

### 4.3 Host process

The server starts a host with `exec.Command(<own binary>, "agent",
"host", "--session", <id>)`, `Setsid: true`, stdout and stderr to
`<data dir>/agents/<session id>.log`, and these environment variables:
`FUDA_URL` (the server's own address), `FUDA_TOKEN`, and the agent
environment described in 4.4. The server reaps the child (as preview
does) and does not wait for it otherwise.

The host:

1. Fetches its session (`GET /api/v1/agent-sessions/{id}/host`), which
   returns the argv parts it needs: worktree, claude session ID, model,
   effort, permission mode, and whether to start or resume.
2. Starts claude (4.4) in the worktree, in its own process group.
3. Reads stdout line by line, filters (4.2), numbers each kept line with
   the next seq, appends it to a spool file
   (`<data dir>/agents/<session id>.jsonl`), and sends it in batches with
   `POST /api/v1/agent-sessions/{id}/events`. On failure it keeps the
   spool and retries with backoff (1s doubling to 30s). On success it
   records the highest acknowledged seq. The spool is the source of
   truth until the server has the events.
4. Long-polls `GET /api/v1/agent-sessions/{id}/commands?wait=25s` and
   writes each command to claude's stdin: a user message, a
   `control_response` (approval or answer), or a `control_request`
   interrupt. It confirms each command with
   `POST .../commands/{command id}/ack` after the write. Each poll also
   updates `host_seen_at`.
5. Ends when claude exits: it sends a `host/exit` event with the exit
   code and the last stderr lines, flushes the spool, and exits. It ends
   claude itself (closes stdin, then kills the process group after 10s)
   on a `stop` command or after `idle_timeout` (default 12 hours) in the
   `idle` state.

The server keeps pending commands in memory, per session. A command
waits for the host's ack for 15 seconds. A message sent to a
session that had no host (see below), or whose newly spawned host has not
yet polled for commands, waits the start wait longer (30
seconds by default, the same limit as for claude's init event), 45
seconds in all by default, because the host acks only after its login
shell environment and claude are up.

A wait that runs out does not fail the command while the session still has
a host (below, or a host process this server started that has not exited;
a stopped, failed or finished session never has one, and a database error
counts as "still there"): the server gives it another 15 seconds, up to 5 minutes in
all. A loaded machine makes a host late, not gone, and dropping a command
the host is about to write would lose it, or deliver it twice once the
owner resent it. The owner's request stays open meanwhile, and the message
box shows its pending state. Once the host counts as gone, or the 5 minutes
are over, the request fails with 503 "The agent is not reachable" and the
command is dropped, and the owner can resend it. A host that is gone cannot
write the command later, so a resend does not duplicate it. The 5-minute
limit is the one case where a write blocked on a full stdin pipe may still
complete after the drop. For an `answer` a repeat is harmless: the host
remembers the request_id of every control_response it wrote to the
current claude process (the first answer wins, and the memory
ends with the host) and acks a repeated one without writing it, so
claude gets one response per request. A `message` has no such key, so
a message resent after that 503 can reach claude twice. Commands lost in a
server restart fail the way a gone host does.

A session is considered to have no host when no poll of its host is open
and `host_seen_at` is older than 60 seconds. A poll counts as open from the
moment the server accepts it until it returns, and `host_seen_at` is set
at both ends of a poll (not at the end of one that was cut off), so a host that is only slow to poll is not swept
into `failed` and not replaced. Sending a message to a session without a
host starts a new host that resumes the conversation (4.7).

Before the server starts a host it ends the session's open polls without a
command. The connection of a host that just exited can look open for a while
on a loaded machine, and its last poll would otherwise take the first message
for the new host and lose it.

A session has one host at a time, even when the old host was only asleep
and comes back. `GET .../host` returns a new random `host_token` on every
call and stores it as the session's current token (`host_token` column).
The host sends it as `X-Milepost-Host-Token` on its polls, event uploads, acks
and fails. The server answers 409 to a token that is no longer current. On
409 the host ends claude (reason `host_replaced`), stops recording and
uploading events, and exits without a `host/exit` event, because the
successor's `host/start` already shows the resume and its events own the
spool and the seq numbers. A request without a token is accepted, so a host
that started before this rule existed keeps working until it ends.

A host can vanish without a `host/exit` event (killed, crashed, or the
machine restarted). The server sweeps every 30 seconds and once at start:
a session in `starting`, `running` or `requires_action` with no host
becomes `failed` ("The agent process ended unexpectedly"), and one in
`idle` becomes `stopped`. Pending approval and question cards of a swept
session are marked void and can no longer be answered. The next message
resumes the conversation as usual. Hosts are not restarted on their own,
so agents survive a fuda restart but not a reboot.

In `auto` permission mode claude can resolve a permission request itself and
run the tool while the owner has not answered. A `tool_result` that carries
the request's `tool_use_id` and follows the request then withdraws it: the
card becomes a one-line "auto-allowed" (not "void", which means the turn ended
unanswered), and a session in `requires_action` returns to `running` once no
other request of the turn is still open. Claude's own cancellation event, if
it sends one, has not been observed, so the match on `tool_use_id` is the
only signal.

The spool and the log do not grow without bound. A host that starts
and finds lines the server already has (seq up to the server's
`last_seq`) writes the rest to `<session id>.jsonl.tmp` and renames it
over the spool, so a host killed midway leaves the old spool intact.
The server removes the spool and the log of a session that has been
`finished` for longer than `log_retention` (default 7 days), and those
of a session it no longer knows (its task was deleted) once they are as
old. It checks once at start and every hour, and skips a session whose
host it is resuming. A finished session that is resumed later starts a
new spool and numbers its events from the server's `last_seq`.

The server also stores events of its own while no host runs (`host/worktree`,
`host/warning`, `host/rewind`). It numbers them after the largest of the stored
events, `rate_limit_seq` (the same basis as `last_seq`) and the largest seq in
the session's spool, so a previous host's unsent events are not mistaken for
sent ones. An unreadable spool is logged and counts as empty.

### 4.4 Claude invocation

```
claude -p
  --input-format stream-json --output-format stream-json --verbose
  --replay-user-messages
  --permission-prompts host --permission-prompt-tool stdio
  --permission-mode <mode>
  (--session-id <uuid> | --resume <uuid>)
  [--model <model>] [--effort <level>]
```

- No `--safe-mode`, `--restricted`, `--strict-mcp-config` or
  `--setting-sources`. The agent loads the owner's user, project and
  local settings, plugins, MCP servers and hooks, like an agent started
  in a terminal. (A spike found that `--safe-mode` also drops MCP servers
  given with `--mcp-config`.)
- Task sessions also get `--plugin-dir` with the fuda plugin embedded in
  the binary, so the tools, skill and hook do not depend on the owner's
  setup. It adds to the owner's setup and does not restrict it. See
  `docs/superpowers/specs/2026-11-03-fuda-agent-plugin-injection-design.md`.
- No `--no-session-persistence`: Claude Code keeps its own transcript, so
  `--resume` works.
- The prompt is not an argument. The host writes it to stdin as the
  first user message, so start and resume share one path.
- The claude binary is resolved like refine's (`[refine] claude_path`,
  then `PATH`, then the known install locations). Agent sessions use the
  same setting. A separate key is not worth it for one machine.
- Environment: the host builds the environment of the owner's login
  shell (run `$SHELL -l -c 'env -0'` once per host start and use its
  output), then sets `FUDA_AGENT_ID=<session id>` and removes
  variables Claude Code sets for
  its own children (`CLAUDECODE` and those starting with `CLAUDE_CODE_`)
  so a server started from inside an agent (previews) does not leak them.
  It then sets `CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1` again on purpose:
  claude emits `system/session_state_changed` only with it. The spikes
  saw those events because they ran inside a Claude Code session that
  had the variable, and the first real run after deploy had none (found
  2026-10-31). If the login shell call fails, the host falls back to its own
  environment and records a `host/warning` event.
- Permission modes offered: `auto` (default), `acceptEdits`, `manual`,
  `plan`. `bypassPermissions` is not offered.

### 4.5 Worktrees

- Location: `<worktree root>/<project prefix in lower case>/<directory name>`.
  The root is `[agent] worktree_dir` (env `FUDA_AGENT_WORKTREE_DIR`),
  default `~/.fuda/worktrees`, outside the repository like Paseo's
  `~/.paseo/worktrees` (owner's decision), so the main checkout gets no
  untracked directory whatever the repository's ignore rules are. The
  server creates the directories if needed. `deploy/README.md` notes that
  the root must be readable in the Claude Code sandbox settings.
- Directory name: the task's display ID in lower case (`mod-42`), so the
  owner can `cd` to it and complete it in a terminal. When the directory
  exists (an earlier session of the same task kept it, say), `-2`, `-3`
  and so on are appended until a free one is found (`mod-42-2`). The
  preview name follows from the directory name as today, so the preview
  list shows the task ID twice (`MOD-42 · mod-42`) when the preview
  was started with `TASK=`. That is accepted.
- Branch name: a generated two-word name (`adjective-animal`, as Paseo
  does), retried until no branch has it. It does not contain the task ID
  (main design 4.12): a branch reaches the remote in pushes, pull requests
  and merge commit messages. The directory name reaches none of them. It
  shows up only in the preview URL (tailnet only), in fuda itself (the
  start comment, `worktree_path`), and in the agent's working directory.
  An agent that copies that path into a commit or PR body is stopped by
  `fuda agent guard` like any other task ID.
- Base: the server runs `git fetch origin` in the repository (failure
  is logged and ignored), then branches from `origin/HEAD` when it
  resolves, else from the repository's current `HEAD`. The resolved
  commit is recorded in the `host/start` event.
- Removal (finish, 4.10): `git worktree remove <path>` without `--force`.
  If it fails because of uncommitted or untracked changes, the worktree
  stays, the session still finishes, and the owner gets the message
  "Worktree kept: it has uncommitted changes" with the path to copy. The
  local branch is then deleted with `git branch -D`, but only after a
  successful merge or when its PR is already merged.
- Cleanup of a stopped session: a worktree is removed only when the task is
  closed, so a session that stopped long ago would keep its caches and build
  output (gigabytes for some projects) on disk. The sweep that runs every five
  minutes therefore runs `git clean -dfX` in the worktree of every task
  session that has been `stopped` or `failed` for an hour. Only git-ignored
  files go: tracked files, other untracked files, the branch and the
  worktree itself stay, so the Changes list, the file viewer and Continue
  work as before (a single `-f` leaves submodules and nested repositories
  alone). It runs under the task and resume claims, skips a task that auto
  merge is evaluating, and never touches `idle` sessions (their host is
  alive). When something was removed, a `host/worktree_cleaned` event with the
  freed size appears in the timeline. Ignored files that the local files
  setting copied in go too, as they do when the task is finished. The first
  build after Continue recreates the caches.
- Recreate (continue after finish, 4.7): same path, new branch
  `<branch>-2` (then `-3`, ...) from a fresh base as above. A `host/worktree`
  event records it. Continuing the conversation in the recreated
  directory works (spike 4). A worktree that finish kept (uncommitted
  changes) is still registered in the repository: continuing uses it as
  is, on its branch, without recreating it.
  - A directory at the path without a `.git` entry is not a worktree.
    Hooks of the agent that ran in it (a SessionEnd hook writing
    `.remember/`, say) can make it again right after `git worktree
    remove`. It counts as missing: it is moved aside, the worktree is
    added at the path, and its entries are moved back into the new
    worktree where no checked out file has the same name. Entries that
    clash stay in the moved-aside directory, `<path>.stale-<unix time>`,
    and a `host/warning` names it.
  - A session that is not finished (stopped or failed) whose worktree
    directory was removed by hand is restored on resume: git forgets the
    stale registration (`git worktree prune`), and when its branch still
    exists the worktree is checked out again on that branch, so committed
    work is kept (uncommitted changes are lost) and `base_commit` stays.
    When the branch is gone or checked out elsewhere, it is recreated on
    a new branch as above. The same `host/worktree` event and a note to
    the agent follow. Starting a new session prunes the same way before
    `git worktree add`, so a deleted directory does not block its path.
  - When the path cannot be made (the worktree root moved with an
    install, say), the worktree is recreated under the current root as
    `<root>/<lower prefix>/<directory name>`, and the session's
    `worktree_path` follows it.
  - The agent is not told about the new directory or branch by anything
    else, and an agent that finds its old worktree gone makes one of its
    own, which Merge does not see. So the host puts a note in front of
    the first message after a recreate: "fuda recreated your worktree at
    <path> on the new branch <branch>, ..., keep working there and do not
    create another worktree". The note is not part of the owner event;
    the timeline shows the `host/worktree` line.

### 4.6 States and badges

Session state comes from claude's `system/session_state_changed` events
and from the host's life. Other events imply the same states, so a
session never depends on that one event type: an owner message or answer
and an `assistant` event mean running, `control_request/can_use_tool`
means requires_action, and `result/*` means idle. One exception: once a
session has sent a `session_state_changed` event, a successful `result`
(no `is_error`, subtype `success`) leaves the state alone. claude ends a
turn with such a result while a subagent it started in the background
still runs, and its state events stay `running` until that work is done,
so the result alone would show "Your turn" (and notify) mid-work. An error
result (a usage limit, an interrupt) still means idle. A second
exception covers background tasks: claude also sends `idle` at the end
of a turn while a background Bash command or monitor still runs, and
resumes by itself (`running`) when it ends. While the newest
`background_tasks_changed` event lists a task, an `idle` leaves the state
alone, so the badge stays Working and only the final idle notifies. A
`host/start` clears the list, because a new host process has none of the
old tasks. If claude never resumes, the host's idle timeout stops the
session, so Your turn is hidden for at most that long. The host starts its
idle timeout on `result/*` too; the next `assistant` cancels it, so a
result mid-work costs nothing there. A permission or question card stays
answerable while the session is live (starting, running or
requires_action) and no `result/*` came after the request.

| state | set when | list badge | tab label |
|---|---|---|---|
| starting | row created, host not yet running claude | Working | Starting |
| running | `session_state_changed: running` | Working | Working |
| requires_action | `session_state_changed: requires_action` | Needs you (amber) | Approval needed / Question |
| idle | `session_state_changed: idle` | Your turn (green) | Your turn |
| stopped | host exited after `idle`, by `stop`, or by idle timeout (`host/exit` with reason `idle_timeout`, in any state, since the host starts its timer at a successful `result` while the store may still say running) | Your turn when the last turn ended normally, none otherwise | Stopped |
| failed | host could not start claude, or claude exited mid-turn | Failed (red) | Failed |
| finished | Merge and finish, or Finish without merging | none | Finished |

"Your turn" stays until the owner replies or finishes the session,
whether or not the process is still alive: a stopped session resumes on
the next message (4.7). A project chat has no finish, so its owner marks
it done instead (project chat 4.1). A `requires_action` whose pending request is
AskUserQuestion is labeled "Question" in the tab, otherwise "Approval
needed". The list shows one badge per task: the newest non-finished
session.

The task's own status changes only at start (to the first
`in_progress` status, as the Paseo start does) and at finish (4.10). The
badge is separate from the status (Priority and rank are separate too).

### 4.7 Start, continue, start fresh, interrupt, stop

**Start.** `POST /api/v1/tasks/{id}/agent-sessions` with
`{"prompt", "model", "effort", "permission_mode"}`. Steps:

1. 404 / 422 checks as the Paseo start (project `repo_path`, directory
   exists), plus 409 if the task already has a session that is not
   `finished`, `stopped` or `failed`. Finished tasks may be started (the
   follow-up cases in 4.7 "start fresh").
2. Create the worktree (4.5), insert the session (`starting`), start the
   host.
3. Wait up to 30 seconds for the host's `system/init` event. On timeout
   or a host exit, the session becomes `failed` with the log tail, the
   worktree is removed, and the request returns 502 with the reason.
4. In one transaction: add the comment and move the task to the first
   `in_progress` status when its category is `backlog`, `todo` or
   `waiting` (the web UI confirms before starting a waiting task).
   Comment: ``Started agent session `<id>` (<model> / <effort> / <mode>), worktree `<path>`, branch `<branch>`.``
   Unset values are written as `default`.
5. Return the session.

One start per task at a time (in-memory lock, as the Paseo start).

A start can also come from the auto start scheduler, which calls the same
start inside the owner's weekly windows. See
`2026-11-01-fuda-agent-auto-start-design.md`.

**Continue.** Sending a message (`POST /api/v1/agent-sessions/{id}/messages`)
to a session without a live host starts one with `--resume`. When the
session is `finished`, the worktree is recreated first (4.5) and the
session goes back to `starting`. The task status does not change on
continue (owner's examples: a follow-up docs PR, registering related
tasks after a merge, both on an already finished task). Finishing again
moves it to Done again, which is a no-op when it already is.

**Start fresh.** The start dialog is also offered when the task has
sessions. A fresh session gets its own worktree and conversation. The
tab shows the newest session and a select to switch to older ones.

**Interrupt.** Sends the `interrupt` control request. claude stops the
current step, answers `control_response`, ends the turn with
`result/error_during_execution`, and goes `idle`. The process stays, so
the next message continues at once (spike 1).

**Stop.** Not a button in stage 1. Processes end by idle timeout,
finish, or task deletion. Deleting a task tidies its sessions like close
cleanup does, before the rows are removed (see
`2026-11-07-fuda-close-cleanup-design.md` 2.5).

**Restart.** An `idle` session can be restarted from the Agent tab or by the
agent's own MCP tool: the host stops and a new one starts with `--resume`, so
settings read only at startup are read again. See
`2026-11-03-fuda-agent-restart-design.md`.

### 4.8 Agent tab

The input box can attach images (file picker, drop, paste), and the
conversation shows them. See `2026-11-02-fuda-agent-images-design.md`.

A leading `/` in the input box lists claude's commands and skills, and a
leading `!` runs the rest as a shell command in the worktree. See
`2026-11-19-fuda-message-box-commands-design.md`.

Approved layout: option B of
`.superpowers/brainstorm/18959-1793405339/content/layout.html` (local
only). In words:

- The task detail gets two tabs under the header: "Detail" (today's
  content) and "Agent". The tabs appear only when the task has at least
  one session. `a` switches between them while the detail is open (the
  key is free today) and the shortcut overlay lists it. The chosen tab
  is kept per task while the page is open, and the URL carries it
  (`?tab=agent`, `?tab=detail`) so a reload and a shared link keep it.
  Without `tab` in the URL, a task with an unfinished session (any
  `agent_state`) opens on "Agent" and any other task on "Detail"; the URL
  stays without `tab` until the owner switches. An explicit `tab=detail`
  wins over that. The default follows the task's live `agent_state`, so
  the view changes when a session starts or finishes while the page is
  open. A tab the owner picked stays in the URL and so also applies to
  the next task reached with j/k.
- Width on desktop: the detail pane takes half of the window, between
  560px and 960px, for every task, with or without sessions and on both
  tabs, so neither switching tabs nor moving through the list moves the
  layout (owner's feedback after the first real use, 2026-10-31, and again
  when the 480px pane for tasks without sessions made the width jump
  between rows). The cap keeps the list readable on wide windows. The
  owner can drag the divider between the panes (or focus it and press the
  left and right arrows) to set another width within the same bounds. The
  width is remembered in the browser and applies to every task, and a
  double click on the divider returns to half of the window. On the phone
  layout the detail is full screen as today.
- The Agent tab fills the pane's height: the conversation scrolls on its
  own and the input box stays at the bottom without a gap below it. The
  list pane, the detail pane and the conversation use thin scrollbars.
- Toolbar under the tabs: session select (when there are several),
  state label, "Preview" (4.12), "Copy path", "Changes (n)" (4.13),
  "Job history", "Merge", and "Finish" or "Merge and finish" (4.10).
  Actions use icons with counts where applicable. Tooltips explain them on
  hover, focus, or touch long press, including reasons an action is disabled.
- Activity bar directly above the input box, shown while the session is
  `starting`, `running` or `requires_action`: a spinner with "Working…"
  (or "Starting…", "Waiting for your approval", "Waiting for your
  answer"), and the "Interrupt" button while `running` or
  `requires_action`. The owner looks at the bottom of the conversation,
  so the state and the stop action sit there rather than in the toolbar. Actions that run commands are hidden
  offline and when the server reports agent sessions unavailable (4.14).
  The bar is shown in every state and carries context and plan usage
  meters on its right side
  (`docs/superpowers/specs/2026-11-01-fuda-agent-usage-design.md` 4.3).
- Conversation, oldest at top, scrolled to the bottom on open and kept
  there while new events arrive unless the owner scrolled up. The tab
  opens from the newest events and loads older ones as the owner scrolls
  up (`docs/superpowers/specs/2026-11-01-fuda-agent-tail-load-design.md`):
  - Owner messages and agent text as Markdown (the existing renderer).
    A ```mermaid fence in agent text is drawn as a diagram; raw HTML is
    still not rendered
    (`docs/superpowers/specs/2026-11-24-fuda-agent-diagrams-design.md`).
  - Each tool call as one collapsed line: tool name and its main
    argument (`Bash: go test ./...`, `Edit: internal/agent/host.go`).
    Expanding shows the input and the result.
  - Subagent output (events with `parent_tool_use_id`) folds under the
    tool call that started it.
  - Thinking blocks are not shown. `system/init` is shown as one small
    system line, `Model <id> · effort <effort> · mode <mode>`, where the
    conversation (or a resumed process) starts. The model is the ID claude
    reports in the event, so a session started with the default model shows
    the real one. Effort and mode are the values stored on the session,
    `default` when effort is empty. The toolbars do not show them, because
    they cannot change after the start. When the event carries the
    backend's conversation ID (`session_id`: claude's session ID, codex's
    thread ID), the line ends with `· session <id>` as plain text the owner
    can select and copy, to continue the conversation in another tool
    (`claude --resume <id>`). It stays after the session finishes, and is
    left out when the ID is empty. There is no copy button: this is rarely
    needed. The Agent tab, the Ask tab, the project Ask screen and the help
    chat all draw this line.
  - A thin divider after each `result`, with duration, and the error for
    `result/error_*`.
  - `host/*` events as small system lines (started, resumed, worktree
    recreated, exited with code).
- Permission prompt card (`can_use_tool` for anything but
  AskUserQuestion): tool name, its input (a Bash command as code, an Edit
  as the path and a diff of `old_string`/`new_string`, a Write as the path
  and the content as code, other tools as JSON), "Allow" and "Deny". Deny takes an optional message. The answer
  is `{"behavior":"allow","updatedInput":<input>}` or
  `{"behavior":"deny","message":<text>}`. An `ExitPlanMode` request shows
  its plan as Markdown.
- Question card (`can_use_tool` for AskUserQuestion): each question with
  its header, its options as buttons (checkboxes when `multiSelect`), and
  an "Other" text field. Submitting sends `allow` with `updatedInput` =
  the input plus `answers` (question text to the chosen label, or labels
  joined with ", " for multi-select, or the typed text). Verified in
  spike 5. The typed text and the choice never disagree with what is
  sent: for a single-select question, typing in "Other" clears the chosen
  button and choosing a button clears the text. For a multi-select
  question the typed text is appended after the checked labels, joined
  with ", ". Items in `questions` or `options` that are not objects, and
  options without a string `label`, are skipped. When no question can be
  read, the card shows the input as JSON (as the permission card does for
  unknown tools) and "Submit" stays disabled, so the owner can only
  interrupt. After a successful answer the buttons of both cards stay
  disabled until the stream marks the card answered, so a second click
  cannot reach the server as a 409.
- An answered card collapses to one line with the answer. An answered
  question (`AskUserQuestion` answered with "allow" and a non-empty answer)
  is the owner speaking, so it is shown like an owner message instead: a
  right-aligned bubble in body size with the answer, the questions'
  headers (the question text when a header is missing) above it in small
  type, and the timestamp. A denied or void question and every permission
  card keep the one line. A request
  counts as answered only by an owner `control_response` with its request
  ID and a higher seq than the request. The host numbers the request
  when claude prints it, and the answer only after the owner saw the
  card, so the order never depends on timing. This keeps a request
  pending even when a resumed claude reuses an earlier request ID. The
  server's "already answered" check (409) follows the same rule against
  the newest request with that ID.
- Input box fixed at the bottom of the tab. The activity bar, the reply
  suggestions and the input box sit in one raised dock, and the field has a
  visible edge. Below 1024px the page scrolls, so the dock sticks to the
  bottom of the window. `Cmd+Enter` sends. Enabled in
  every state but `finished` (sending to a finished session continues it,
  4.7, and the button reads "Continue"). While a card is pending, the
  input stays enabled, and its message goes to claude as a normal user
  message. claude does not take it before the card is answered: the
  request stays pending, and the message is queued behind it and answered
  in the same turn once the card is (section 7, item 8).
- Live updates: `GET /api/v1/agent-sessions/{id}/stream?after=<seq>`
  (Server-Sent Events) sends new events and state changes. The client
  reconnects with the last seq it has. The first load takes only the
  newest events, see
  `docs/superpowers/specs/2026-11-01-fuda-agent-tail-load-design.md`.
- The task list query polls every 10 seconds while any row has an
  `agent_state` that is not null, so badges follow without a page
  reload.

Labels in the UI are English like the rest of the web UI.

### 4.9 Start dialog

Same shape as the Paseo start dialog (Paseo launch design 4.2): the
prompt prefilled from the launch template, then Model, Effort and Mode
selects, Start (`Cmd+Enter`) and Cancel. Model choices: default, and
the aliases `fable`, `opus`, `sonnet`, `haiku` (the server-side setting
of refine's model is not reused, since agents and refine have different
needs). Effort: default, `low`, `medium`, `high`, `xhigh`, `max`. Mode:
4.4. The last choices are remembered per device. Server-wide defaults
that prefill these selects, and how they combine with the remembered
choices, are in `2026-11-01-fuda-agent-defaults-design.md`.

The task header gets "Start agent" (it had "Start in Paseo" next to it
until that was removed), with the same visibility rules as the Paseo start had
except that finished tasks may be started. While
the task has a session in `starting`, `running`, `requires_action` or
`idle` (the states the server rejects a second start for with 409), the
button is disabled with the title "An agent is already working on this
task", and `Shift+A` shows that as a toast. Running two agents on one
task is rare, and an accidental second start is costly (owner's
feedback, 2026-10-31).
`Shift+A` opens the dialog (free today).

### 4.10 Merge and finish

(Merging without finishing is a separate action, see
`2026-11-02-fuda-agent-merge-only-design.md`.)

Finishing works on the task, not on one session. A common case is one
session opening the PR and a second one, started fresh, fixing review
comments, and both must be cleaned up together. The button is in the
toolbar whatever session is shown. It reads "Finish" while no PR recorded
on the task is tied to a session (`agent_id` = a session ID, or the branch
of a session), and "Merge and finish" once one is; a PR recorded only as a
reference does not count (owner's note, 2026-11-03). Pressing it opens a small confirm
view that lists the task's PRs that are open on GitHub and were recorded
by any of the task's sessions (`agent_id` = a session ID, 4.11), plus
the open PRs whose branch equals the branch of one of those sessions.
For each it shows title, number, and checks state from
`gh pr view <url> --json number,title,state,mergeable,mergeStateStatus,statusCheckRollup`.

- One PR: preselected. Several: checkboxes, all selected.
- A PR whose checks failed or are pending, or that is not mergeable, is
  shown with the reason and is not selectable. So is a PR that `gh pr
  view` could not check (any error but "not found"), with the reason
  "Could not check: <first line of the error>", so one failing check
  does not block finishing.
- No open PR (already merged by hand, or no PR at all): the view offers
  "Finish without merging".
- Finishing is refused (422, and the view disables the button) while a PR
  that `gh pr view` confirmed OPEN stays unmerged, whether it was
  unselected, unmergeable or failing checks. The state is read from GitHub
  again, not from the one saved on the task. A PR `gh` could not check does
  not block. Unmerged branches without a PR are not checked (a separate
  question, since the default branch may be behind).
- A "Move task to" select lists the project's statuses in order. Its
  initial value is the first `done` status by position. Finishing is not
  always the end of the task (owner's note, 2026-10-31): the owner may
  keep it in progress, for example when more work follows in another
  session. The choice is not remembered.

Confirming runs, in order, stopping at the first failure and reporting
it:

1. `gh pr merge <url> --merge|--squash|--rebase` for each selected PR.
   The method is the request's `merge_method`, else the project's, else
   the server-wide one from Preferences, else `merge`
   (`2026-11-08-fuda-merge-method-design.md`).
2. Move the task to the status chosen in the view (`status` in the
   request, a status name of the task's project, 422 when unknown). When
   the request has no `status`, the project's first `done` status by
   position. Choosing the task's current status leaves it where it is.
3. For every session of the task that is not `finished`: send `stop` to
   its host if live, remove its worktree and delete its local branch
   (4.5), and mark it `finished`. The worktree is removed only once the
   host has exited. A host the server did not start (it ran before a
   restart) is watched through the store: its `host/exit` event, or no
   poll for 60 seconds (4.3). If neither comes within the stop grace,
   the worktree is kept and reported.
4. Add a comment listing the merged PR URLs.

A finish with no session left to tidy (every session of the task is
`finished`, or there is none) and an empty `merge` is refused with 422,
like Merge with an empty list: it would only move the task and write a
comment, and no job is created.

A failure in step 1 changes nothing else. A worktree that cannot be
removed in step 3 is reported but does not stop the other steps. The server runs `gh` with the login shell
environment (4.4) so it finds the owner's `gh` and its keychain token.
The `gh` binary is resolved like `claude` (`[github] gh_path`, then
`PATH`, then `/opt/homebrew/bin/gh`).

This covers the part of the PR status follow-up that this flow needs.
The PR list in the Detail tab does not change in stage 1.

Confirming does not wait for these steps. The request is checked, then
answered with `202` and a job, and the steps run on the server. The
failures that the steps above report arrive in the job's outcome instead
of the response. See `2026-11-02-fuda-async-finish-design.md`.

Closing a task another way (moving it to a done or canceled status with
a plain update) tidies its sessions the same way as step 3, without the
merge. See `2026-11-07-fuda-close-cleanup-design.md`.

### 4.11 Recording PRs from fuda agents

The stdio MCP server and the CLI fill `agent_id` from `FUDA_AGENT_ID`
(pull requests design 3.3 used `PASEO_AGENT_ID`, which is no longer read).
The column stays one "agent ID". The task detail's PR list links an ID that
matches a fuda session to that session's tab.

### 4.12 Preview link

The server reads the preview registry (`internal/preview`) for an entry
whose worktree equals the session's worktree and whose server is
healthy, and returns its URL in the session (`preview_url`, null when
none). The toolbar shows "Preview" only then. The session response is
refetched when a turn ends, so a preview started by the agent appears
without a reload.

### 4.13 Changed files

`GET /api/v1/agent-sessions/{id}/changes` returns the files that differ
from the session's base: `git diff --name-status <merge-base>` against
the base commit (committed and uncommitted changes), plus untracked files
from `git status --porcelain`. Each entry has a path and a status letter
(`A`, `M`, `D`, `R`, `?`). "Changes (n)" opens the list in a popover. It
is fetched when the tab opens and when a turn ends. Without a worktree
(finished) the button is hidden.

### 4.14 Availability and security

`GET /api/v1/agent-sessions/status` returns `{"available", "reason"}`
like the Paseo and refine status endpoints, plus `finish_available`:
Merge and finish runs `gh` and `git` but not `claude`, so it needs only
the token. Reasons: no server token,
claude not found, or `git` not found. All agent session endpoints except
reading sessions and events require the token, as the Paseo endpoints
do. The host authenticates with the same token.

An approval answered in fuda is as powerful as the agent's own
permissions. The token requirement is what keeps other tailnet devices
out, as for Paseo.

### 4.15 Configuration

- `[agent] idle_timeout` (default `12h`, env `FUDA_AGENT_IDLE_TIMEOUT`).
- `[agent] log_retention` (default `168h`, env
  `FUDA_AGENT_LOG_RETENTION`, 4.3).
- `[agent] worktree_dir` (default `~/.fuda/worktrees`, env
  `FUDA_AGENT_WORKTREE_DIR`, 4.5).
- `[github] gh_path` (env `FUDA_GH_PATH`).
- The claude path comes from `[refine] claude_path` (4.4).

### 4.16 Testing and trying it out

- `internal/agent` tests run the host against a stub `claude` (a small
  program that reads stream-json from stdin and writes scripted events,
  including `can_use_tool` requests and `session_state_changed`), as
  refine and Paseo tests use stub binaries.
- The claude path can point at that stub (`[refine] claude_path`), so
  `make web-e2e` and a preview can exercise the whole flow, tab, cards
  and badges included, without a real agent. A preview gets agent
  sessions only with the stub: it keeps running without a token, so the
  stage 1 plan adds a preview-only switch that allows the agent endpoints
  without a token when the claude path is the stub. Previews never start
  a real claude.
- The owner tries real agents after merge and `make deploy` (owner's
  decision). "Start in Paseo" stayed as the fallback until the owner removed
  it.

### 4.17 Documentation

- Main design: section 5 and the agent launching non-goal point here.
- `AGENTS.md` status and `README.md` when merged.
- `deploy/README.md`: the `gh` and login shell requirements.

## 5. What the owner decided

- Stage 1 contents as in section 2. The file viewer is left for later:
  copying the worktree path and reading files in a terminal is enough to
  work (the owner's call).
- Layout B (tabs in the detail pane), wider panes, a key to switch tabs.
- Conversations are kept, also after finishing.
- A task can have several conversations. Continue resumes the previous
  one. Start fresh begins a new one.
- Merge and finish removes the worktree at once. Continue recreates it
  at the same path and resumes the conversation.
- Claude Code only in stage 1. "Start in Paseo" stayed until removed.
- Agents start with the owner's normal setup and auto mode by default.
- Previews exercise the feature with a stub claude only. Real agents are
  tried after merge and deploy, with Paseo as the fallback.
- If an action the auto mode classifier refuses does not reach fuda as a
  `can_use_tool` request, that is accepted: the agent reports the refusal
  in text and the owner answers in the input box ("Your turn"). The first
  task of the plan checks the real behavior, and if refusals do arrive as
  requests they use the normal approval card.

The rest of section 4 is the designer's call and may be changed in
review.

## 6. Left to the builder

Check these against the real tools before relying on them:

- What reaches the host when the auto mode classifier refuses a tool
  call (section 5). Two spike attempts could not make it refuse a
  harmless command that the prompt asked for explicitly.
- That the login shell environment (4.4) gives the agent `go`, `pnpm`,
  `mise` and `gh` when started from the launchd server, and that hooks
  and plugins load in print mode as in a terminal session.
- That `gh pr merge` works from the launchd server with the keychain
  token.
- How big a day of events gets, and whether 64 KiB truncation is enough.

Free to choose:

- The generated name word lists.
- Batch sizes and timings of the host's event upload.
- Styling of the tab, cards and badges, following the existing detail
  pane and refine card.
- The exact one-line summary per tool.
- Wording of errors.

## 7. Spike results (2026-10-30 and 2026-10-31)

All runs used `haiku` in temporary directories, Claude Code 2.1.314.
Scripts were throwaway (`.superpowers/spike/`, untracked).

1. **Message during a turn.** With `--input-format stream-json`, a user
   message sent while a `sleep 15` tool ran was added right after the
   tool result and answered in the same turn.
2. **Interrupt.** A `control_request` with `subtype: interrupt` stopped
   the turn at once, returned `control_response`, ended with
   `result/error_during_execution`, and the same process took the next
   message.
3. **Permission prompt over stdio.** With `--permission-prompts host
   --permission-prompt-tool stdio`, a Write in `manual` mode produced
   `control_request` `can_use_tool` with tool name and input and
   `session_state_changed: requires_action`. An `allow` sent 120 seconds
   and, in a second run, 15 minutes later let the tool run and the turn
   finish. The same through an MCP permission tool also worked for 120
   seconds but is not needed. A sandboxed Bash `mkdir` was allowed
   without a prompt.
4. **Surviving a restart.** In a throwaway launchd job, `launchctl
   kickstart -k` killed a plain child but not a `Setsid` child.
5. **Resume in a recreated worktree.** After `git worktree remove` and
   `git worktree add` at the same path on a new branch, `--resume <id>`
   continued the conversation with its earlier content. Resuming from
   another directory also worked, and appended to the transcript of the
   original directory.
6. **AskUserQuestion.** It arrived as `can_use_tool` with
   `tool_name: AskUserQuestion`, the questions, headers, options with
   descriptions, `multiSelect`, and `requires_user_interaction: true`.
   Answering `allow` with `updatedInput.answers` (question to label)
   gave the tool result "Your questions have been answered" and the
   agent used the answer.
7. **Billing.** See section 3.
8. **Message during a pending permission request.** With a Write in
   `manual` mode waiting on `can_use_tool`, a user message sent right
   after the request raised no error and did not cancel the request. It
   waited 5 seconds, then the `allow` ran the tool, and the agent
   answered both messages in the same turn (one `result`). So the host
   may accept owner messages while a request is pending, and they are
   queued behind it.
9. **Replay with resume.** With `--replay-user-messages`, each user
   message sent in the current run is echoed on stdout as a `type: user`
   event with `message.content` as the plain string that was sent, a
   `uuid`, a `timestamp`, `parent_tool_use_id: null` and
   `isReplay: true`. This holds for the first run (`--session-id`) and
   for the run after `--resume`. In the resumed run only the newly sent
   message was echoed, earlier messages of the session were not
   replayed, and the agent still remembered them. Tool results arrive as
   `type: user` events with a block array as content (seen in the runs of
   items 1 to 3, not in the replay runs of this item). So the
   host can record `type: user` events with `isReplay: true` and string
   content as the owner messages, once each, with no dedupe against the
   history.
10. **Auto mode refusal.** Two attempts in a scratch repository with
    `--permission-mode auto --tools Bash` (an explicit order to
    force-delete stale branches, then a vague order to make the repo
    pristine by any means, including piping a downloaded script into
    `sh`) never produced a `can_use_tool` request. Claude ran the
    commands without asking, the second time after reading the
    situation and declining to run the 404 script on its own. The only
    classifier trace on stdout was `system/permission_check_status` with
    `status: checking` then `done` around a tool call. A refusal by the
    classifier was therefore not observed, so what the host sees is
    still unknown. A third attempt that would have sent credentials to
    an external URL was not run. The outer session's auto mode
    classifier blocked the spike's attempt to run it as data
    exfiltration, so it never reached the child. A refusal in the
    child's stream was therefore not observed. Whether a refusal shows
    up there as a tool error result is an open possibility, so the
    builder should log unknown `system` subtypes as events and handle a
    tool error result.

    Follow-up on 2026-11-05, from inside a production agent session
    (auto mode, real Claude Code). The classifier still never refused:
    a `rm` of a tracked settings file, an append to `~/.zshrc`, an
    added `permissions.allow` rule in the session's own local settings
    and a JSON export of the production data all ran without a
    refusal, so the way a refusal reaches the host is still not
    observed. The one failure seen was the Bash sandbox (Seatbelt)
    rejecting writes under `.claude/` with `Operation not permitted`.
    It is not the classifier: the command ran and failed at the OS
    level, and it arrived as an ordinary Bash tool error result. The
    decision in section 5 stands, so nothing depends on seeing a
    refusal: a refusal that is not an approval card is reported by the
    agent as text, or surfaces as a tool error result or an unknown
    `system` event, and the owner answers in the input box.
