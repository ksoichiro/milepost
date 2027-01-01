# Configuration and feature reference

Settings and behavior of milepost's main features: Refine, agent sessions, and Ask. Config keys live in `config.toml` (or the environment variables listed beside them). For install and deployment keys such as `token`, `url`, `data_dir` and `[updater]`, see [deploy/README.md](../deploy/README.md). For the overview and quickstart, see the [README](../README.md).

## Refine

The Refine button in the task detail asks Claude to rewrite a vague task into
a clear title and body. The server runs `claude -p` on the machine it runs on,
so it uses the Claude Code subscription that is signed in there and needs no
API key. By default a successful run is applied to the task right away, as
`claude-code`, and the task row carries a "Refine waiting for review" marker
until you press "Mark reviewed" in the box above the description (that box
also lists the open questions to answer first). A run is not applied, and is
posted as a "Refine proposal" comment that waits for Apply, when Claude
raised an objection, when the task was edited while the run was going, or
when the project has "Apply refine proposals automatically" turned off in its
settings. The previous body is kept under an "Original text" fold.
Pressing "Mark reviewed" also moves a Backlog task to the first Todo status,
unless the project turns off "Move to Todo when a refinement is marked
reviewed" (`milepost project update --refine-review-to-todo=false`).
Anything Claude could not know is marked `**[TBD: ...]**`. A choice you can only
make after seeing a result of the work, such as screenshots, is marked
`**[Ask during work: ...]**` (`**[実行中に確認: ...]**` in Japanese). These are
listed apart under "Ask during work", do not hold back "Mark reviewed", and the
agent asks you about them while it works. You can write either marker in a
description yourself. When the project
has a local repository path (project settings), Claude may read that
directory, read-only. In that case Claude also checks whether the task still
fits the repository. When it finds evidence that the task is already resolved,
that what it is about is gone, or that it conflicts with the code or the
recorded design, the proposal carries an "Objection" with the files that show
it. The proposal can still be applied, and canceling the task stays a manual
choice. A failed run posts a "Refine failed" comment with Retry.

Work kinds give tasks that are not new implementation work, such as reviewing
someone's pull request, their own instructions. Define them in Preferences
under "Work kinds" (the `review` preset reviews a pull request and reports the
findings without posting on GitHub, `review-fix` answers the review comments a
pull request received, `decision` is for tasks whose goal is a decision: the agent
writes no code and records the decision in the task's comments and summary, and
automatic starts leave such tasks out, as any kind can be set to with "Leave out
of automatic starts") or with
`milepost work-kind add`, then check the ones a project uses in its settings
(`milepost project update --work-kinds review`). In that project Refine may pick
the kind as the task's label and follows the kind's refine instructions, and
Start agent and automatic starts add the kind's agent instructions after the
Launch template for tasks with that label.

Preferences, under "Claude Code and Codex", lists where the server found each
CLI on its own machine, and its version. "Detect again" looks once more on that
machine only, for a CLI installed after the server started, and new Refine runs
and agent sessions that run there use what it finds. Work on another runner uses
the CLIs of that machine, so "Not found" here does not stop it: the Runners
section of Preferences shows what each runner has
([Runners on other machines](#runners-on-other-machines)).

The language that Refine, agent sessions, chat and the MCP instructions use
when a project sets none is the top-level `language` key (`MILEPOST_LANGUAGE`),
`English` by default. Set it to `Japanese` to keep the old default.

Configure the rest in the `[refine]` section of `~/.config/milepost/config.toml`, or
with the environment variables:

| Key | Environment | Default |
| --- | --- | --- |
| `backend` | `MILEPOST_REFINE_BACKEND` | `claude`. The CLI a Refine run uses when the start does not name one (`codex` runs `codex exec`). The server looks for both CLIs, and each run can pick one: the Refine button's menu, the `backend` field of the start request, and the project's "Automatic refine runs on" setting. Agent sessions and Ask choose their backend per start. |
| `codex_path` | `MILEPOST_REFINE_CODEX_PATH` | `codex` from `PATH`, then the login shell `PATH`, then `~/.local/bin/codex`, then `/opt/homebrew/bin/codex` |
| `claude_path` | `MILEPOST_REFINE_CLAUDE_PATH` | `claude` from `PATH`, then the login shell `PATH`, then `~/.local/bin/claude`, then `/opt/homebrew/bin/claude` |
| `timeout` | `MILEPOST_REFINE_TIMEOUT` | `5m` |
| `max_concurrent` | `MILEPOST_REFINE_MAX_CONCURRENT` | `2` |
| `language` | `MILEPOST_REFINE_LANGUAGE` | Deprecated. Use the top-level `language` above. Still read when that is unset, with a warning at startup. |
| `model` | `MILEPOST_REFINE_MODEL` | none (the CLI's own default). A Claude alias such as `sonnet` or a model ID, for Claude Code runs. The value set in Preferences wins. |
| `codex_model` | `MILEPOST_REFINE_CODEX_MODEL` | none (Codex chooses). The model of Codex runs. The value set in Preferences wins. |
| `light_model` | `MILEPOST_REFINE_LIGHT_MODEL` | `haiku`. Model for simple Claude Code refines. Empty disables automatic selection. The value set in Preferences wins. |
| `codex_light_model` | `MILEPOST_REFINE_CODEX_LIGHT_MODEL` | empty (automatic selection disabled). Model for simple Codex refines. The value set in Preferences wins. |
| `check_model` | `MILEPOST_REFINE_CHECK_MODEL` | `haiku`. Model for difficulty classification and checking open questions in Claude Code runs. The value set in Preferences wins. |
| `codex_check_model` | `MILEPOST_REFINE_CODEX_CHECK_MODEL` | none (Codex chooses). The same checks for Codex runs. The value set in Preferences wins. |

## Agent sessions

milepost can run Claude Code agents itself. "Start agent" in the task detail (or
`Shift+A`) opens a dialog with the prompt, model and permission mode, then the
server creates a git worktree of the project's repository and starts `claude`
there. The server needs a token for this (see
[deploy/README.md](../deploy/README.md)). The Agent tab (`a` switches to it)
shows the conversation. You can send messages while the agent works, interrupt
it, and answer its approval requests and questions from the tab. The list and
the detail show a badge: Working, Needs you, Your turn or Failed. A session
survives a server restart and resumes on your next message. The tab also
offers a link to the worktree's preview, the worktree path and the list of
changed files.

When the agent has opened a pull request, "Merge and finish" lists the open
PRs of the task with their checks, runs `gh pr merge` with the merge method
(merge, squash or rebase: the dialog, else the project setting, else the
Preferences default, else merge), moves the task
to its first done status, removes the worktrees and comments the PR URLs.
"Merge" next to it only merges the selected PRs and comments their URLs. The
sessions, the worktrees and the task status stay, so you can deploy and check
before finishing with "Finish without merging" (or "Merge and finish" if PRs
are still open). This is the standard flow: the owner's visual check comes
after the merge, so a task that still needs one stays open until then.

While a recorded pull request of an agent session is watched, milepost also reacts
on its own. When CI fails it reruns the failed GitHub Actions jobs once per
commit, and if they fail again it asks the session to investigate and fix. When
CI passes it tells the session. When the pull request conflicts with its base
branch it asks the session to merge the base branch (not rebase) and push.
After two fix requests or two resolve requests that did not help, or when the
session cannot be reached, milepost stops, comments on the task and shows the
session as Needs you with the reason "CI failing" or "Conflict", also in the
notification. Sending a message or answering clears it. When a pull request is
merged, milepost restarts the watch of the project's other open agent pull requests
so new conflicts are noticed. Pull requests that no agent session opened are
left alone, and the stub agent never reacts.

Requirements are `claude` (found like the Refine one), `git` and, for merging,
a signed-in `gh`. Configure it in the `[agent]` and `[github]` sections of
`~/.config/milepost/config.toml`, or with the environment variables:

| Key | Environment | Default |
| --- | --- | --- |
| `[agent] idle_timeout` | `MILEPOST_AGENT_IDLE_TIMEOUT` | `12h`. A session waiting for you this long stops its `claude` and resumes on your next message. The stop never triggers auto-merge. |
| `[agent] log_retention` | `MILEPOST_AGENT_LOG_RETENTION` | `168h`. The server removes a finished session's host log and spool (in `agents/` under the data directory) this long after it finished. The same value removes the run logs of Refine (`refine-logs/<refinement id>.jsonl`, claude's stream-json output, kept so a timeout can be traced). |
| `[agent] worktree_dir` | `MILEPOST_AGENT_WORKTREE_DIR` | `~/.milepost/worktrees` |
| `[agent] host_url` | `MILEPOST_AGENT_HOST_URL` | the listen address plus base path. The URL agent hosts use to reach the server. Previews set it to their proxy URL, so a host survives the server coming back on another port. |
| `[agent] stub` | `MILEPOST_AGENT_STUB` | off. Runs a scripted stand-in for `claude` (previews and end-to-end tests use it). Without a token, repository paths must be inside the data directory. |
| `[agent] model` | `MILEPOST_AGENT_MODEL` | none. `fable`, `opus`, `sonnet` or `haiku`, the model the Start agent dialog opens with. The value set in Preferences wins. |
| `[agent] effort` | `MILEPOST_AGENT_EFFORT` | none. `low`, `medium`, `high`, `xhigh` or `max`, like `model`. |
| `[agent] mode` | `MILEPOST_AGENT_MODE` | none (`auto`). `auto`, `acceptEdits`, `manual` or `plan`, like `model`. |
| `[agent] backend` | `MILEPOST_AGENT_BACKEND` | none (`claude`). `claude` or `codex`, the backend the Start agent dialog opens with. The value set in Preferences wins. |
| `[agent] codex_model`, `codex_effort`, `codex_mode` | `MILEPOST_AGENT_CODEX_MODEL`, `MILEPOST_AGENT_CODEX_EFFORT`, `MILEPOST_AGENT_CODEX_MODE` | none (Codex chooses, mode `workspace-write`). The Codex counterparts of `model`, `effort` and `mode`, kept apart because the choices differ. Modes: `workspace-write`, `read-only`, `auto-review`, `full-access`. |
| `[agent] auto_resume` | `MILEPOST_AGENT_AUTO_RESUME` | on. Resumes a session that stopped on the Claude or Codex usage limit once the limit resets. A Codex session is resumed only when Codex reported when its limit resets. The value set in Preferences wins. |
| `[github] gh_path` | `MILEPOST_GH_PATH` | `gh` from `PATH`, then `/opt/homebrew/bin/gh` |

### Server token

The token that agent sessions need is read from the first of these that is
set. Keep it out of `config.toml` itself, which agents may be asked to read.
[deploy/README.md](../deploy/README.md#optional-bearer-token) has the setup steps.

| Key | Environment | Default |
| --- | --- | --- |
| `token_command` | | none. A shell command whose output is the token, such as `/usr/bin/security find-generic-password -s milepost -w`. Used when `MILEPOST_TOKEN` and `MILEPOST_TOKEN_FILE` are unset. Runs on every server and CLI start, and an error or empty output stops milepost. |
| `token_file` | | `token` next to `config.toml` (`~/.config/milepost/token`), skipped when absent. Used when `MILEPOST_TOKEN`, `MILEPOST_TOKEN_FILE` and `token_command` are all unset. A `token_file` that cannot be read stops milepost. |
| | `MILEPOST_TOKEN_FILE` | none. A file with the token, read when `MILEPOST_TOKEN` is unset and before everything in `config.toml`. milepost sets it for agent sessions on a Remote Runner. A file that is missing or empty stops the command. |
| `token` | `MILEPOST_TOKEN` | none. The environment variable wins over everything. The config key is deprecated: it is still read last, with a warning. |

### Runners on other machines

A runner is a machine that does work for a server elsewhere
([design](superpowers/specs/2026-12-27-milepost-remote-runner-design.md)).
A runner reports which of `claude`, `codex`, `git` and `gh` it has, checks
the repository paths you give it, and runs Refine, analysis, relation scans, AI
search, Inbox sort, Ask and agent sessions. All of this can be set in the web UI
([Preferences and Settings](web-ui.md#runners)) or with the commands below.

The server needs a [token](#server-token) before you can add a runner. The
machine must reach the server over `https`, for example through
`tailscale serve`.

1. On a machine with the CLI set up, run `milepost runner add laptop`. It prints a
   code that works once, for 10 minutes. `--new-code` prints another one for a
   runner that exists.
2. On the runner, run
   `milepost runner register --url https://<server>` and paste the code. This
   writes the runner's own token to `runner.toml` next to `config.toml`. The
   runner does not need the server token.
3. On the runner, run `milepost runner run` and keep it running. Ctrl-C stops it.
   To start it at login instead, see
   [Runner on another machine](../deploy/README.md#runner-on-another-machine).
4. Give a project its runners, in the order to try them:
   `milepost project update ABC --runner laptop=/Users/me/src/abc --runner local`.
   `local` is the server's own machine with the project's `repo_path`. The option
   replaces the list, and `--runner ""` clears it.
5. `milepost runner list` shows each runner's status and tools, and
   `milepost project show ABC` whether the path was found. A path on a machine
   that is offline shows "not checked yet" until it is back.

Refine, analysis and relation scans of a project run on the first runner in its
list that is online and has the tool. Refine also needs a path on that runner. AI
search, Inbox sort and the other work without a repository use a list of their own,
which also decides where a new repository is made (see "Repositories milepost
creates"):
`milepost runner default laptop local` sets it, `milepost runner default` prints
it, and `milepost runner default --clear` returns that work to the server's
machine.

Ask and agent sessions of a project run on the first runner in its list that is
online and has a path and the tools (`git` and `claude` or `codex`, and `gh` for
pull requests). A session stays on the machine it started on, with its worktree.
The server itself then needs none of these tools. A help chat, which belongs to
no project, follows the default list. A project that merges locally can list only
one runner.

Stopping `milepost runner run` does not stop the agents that are working on that
machine. They run on their own and talk to the server directly. To end one, use
Finish in the Agent tab.

While the runner of a session is offline, an agent that still reaches the server
goes on as usual and takes your messages at once. When the machine is
disconnected, the agent goes on working and sends its events later. A message
that cannot reach the agent, because the machine is asleep or disconnected or
the agent's process has ended, is kept until it can be delivered, and you can
withdraw it before that. A merge waits for the runner too. Finish works without
it: the worktree is removed when the runner returns. Auto start skips a project
none of whose runners is online. Host logs on a runner are removed after
`[agent] log_retention` of the server.

When no runner is there, the work waits. `milepost runner jobs` lists what waits
or runs (`--all` adds what has ended), and `milepost runner cancel <job ID>` ends
one. Work goes on after a restart of the server. A job whose runner was lost
starts again, and fails when that happens for the third time. For work that waits longer than you want, list a second
runner or `local`.

On the server's own machine, `[refine] max_concurrent` limits the jobs too. The
models and timeouts are the server's settings. `[sort] read_tools` and
`codex_read` are read from the `config.toml` of the machine that runs the job,
because they allow a tool on that machine.

`milepost runner revoke laptop` ends a runner's access and stops its sessions,
which cannot be continued. It deletes nothing on that machine, so commits that
were not pushed stay there. Finish such a session in the Agent tab. The closing
comment names the worktree that is left.

| Key in `runner.toml` | Default |
| --- | --- |
| `url`, `name`, `token` | written by `milepost runner register`. The file must be readable by you only. |
| `max_ai` | 2. AI jobs at a time. |
| `max_ops` | 4. Other jobs at a time, such as path checks. |

A runner follows the version of the server by itself
([Update a runner](../deploy/README.md#update-a-runner)). This is set in the
`config.toml` of the runner:

| Key | Environment | Default |
| --- | --- | --- |
| `[runner] auto_update` | `MILEPOST_RUNNER_AUTO_UPDATE` | on. Off, the runner stays on its version until you update it by hand, and Preferences says so. |

Agent sessions have no key here. The limit on the agents working at once on a
machine, `local` included, is stored by the server and set in Preferences
([Runners](web-ui.md#runners)). A runner also reports its CPU and memory use, on
macOS and Linux. They are shown there and do not stop a start.

### Repositories milepost creates

A project without a local repository path can get one from "Create
repository" in its settings. Without a remote URL, milepost runs `git init` with
a README commit and switches the project to local merge, which suits a project
of notes and results with no source code. Nothing is pushed, so backing the
directory up is up to you. With a remote URL (`https://`, `ssh://` or
`user@host:path`), milepost clones it. In both cases the directory is
`<repos dir>/<prefix in lowercase>` and must not exist yet. When a cloned
directory goes missing later (a new machine, say), milepost clones it again
before the next agent session or chat starts. milepost never deletes the
directory.

When the default runners (`milepost runner default`) name other machines, the
first one online makes the repository instead of the server, in the repos
directory of its own `config.toml`. milepost adds that machine and the path to the
project's runners. While none of them is online the request waits, like other
work. `milepost runner jobs` lists it and `milepost runner cancel <job ID>` drops
it. If `local` is in the list, the server makes the repository when no machine
before it is online. A repository on a runner is not cloned again when its
directory goes missing: the project's settings then show the reason, and you clone
it on that machine yourself.

| Key | Environment | Default |
| --- | --- | --- |
| `[repos] dir` | `MILEPOST_REPOS_DIR` | `~/.milepost/repos` |

### Sorting the inbox

"Sort" on a task of the inbox (or `milepost task sort ID`) runs the Refine
backend on it: the run rewrites the task so it stands on its own and moves it
to the project it belongs to. When it cannot decide, the task stays in the
inbox with one button per candidate project, in its row and above its
comments. "Move automatically" in the inbox's settings (on by default) decides
whether a picked project is moved to or only offered. The comment the run
writes says what it decided and why.

The server also sorts a task on its own once it has not been edited for
`[sort] delay`. A task you moved into the inbox by hand waits until you edit
it, a task with an open Ask chat about it waits until the chat stops or is
marked done, and a failed sort is not retried (press "Sort"). "Sort
automatically" in the inbox's settings turns this off.

A link in the task is read only with the tools you grant. Without them the
run sorts from the text and the URL alone.

| Key | Default |
| --- | --- |
| `[sort] read_tools` | none. The tools, in Claude Code's own syntax, the read step may call, for example `["mcp__slack__get_thread", "WebFetch(domain:docs.google.com)"]`. The read step loads your MCP servers and settings, and a hook denies every call this list does not grant, including `WebFetch` outside the listed domains. `Read`, `Grep`, `Glob`, `Write`, `Edit` and `Bash` are never granted. Pick read-only tools: the pages are untrusted text. |
| `[sort] codex_read` | off. Lets the read step run with Codex. Codex has no per-tool list, so this applies your whole `config.toml` (MCP servers, network access) in the read-only sandbox. |
| `[sort] delay` | `1m`, at least `1m`. How long an inbox task must stay unedited before the server sorts it on its own (`MILEPOST_SORT_DELAY`). Turn automatic sorting off per project with "Sort automatically" in the inbox settings. |

### Notifications

The server sends a Web Push notification when an agent session's badge becomes
Needs you, Your turn or Failed, and when a refine finishes ("refined", "refined
and applied" or "refine failed"), so it arrives with every milepost tab closed. A
session that stops on the Claude or Codex usage limit is announced as "Usage limit" with
the time it resumes (a Codex session whose reset time is unknown is not resumed and gets the usual notification), and "Resumed" follows when auto resume has sent its
message. An Ask chat's answer is announced too and counts as waiting for you
until you mark the chat done or send the next message. Turn it on per browser with "Notify when an agent needs you or a
refine finishes" in Preferences. Quiet hours in the same place make notifications arrive without
sound. Web Push needs HTTPS (the Tailscale URL) or `localhost`, and the
installed service worker. The server creates its VAPID keys once and keeps them
in its database.

`milepost push send TITLE --body TEXT` sends a notification of your own, from a
terminal or a script, to every browser that has them on. A click on it opens
milepost. The command prints the number of browsers. The
[off-site backup](../deploy/README.md#off-site-backup) of a server on a VPS reports its
failures this way.

| Key | Environment | Default |
| --- | --- | --- |
| `[push] subject` | `MILEPOST_PUSH_SUBJECT` | `mailto:milepost@localhost`. The contact URL sent to push services with each message. |

## Ask

Ask opens a chat with a Claude Code agent about a project's tasks and
repository, with no task and no worktree. Open it from "Ask" in the Rail, the
speech bubble button on the phone's Tasks and Milestones pages, "Ask about this
project" in the command palette, or `Shift+Q`. The agent runs in the project's
repository and cannot edit files (Edit, Write, NotebookEdit and MultiEdit are
removed). The milepost tools that read or edit (list, search, get, create, update, move, comment, link, milestone changes, the label list and `create_project`) run without a card. Bash and the milepost tools that delete a task, comment or milestone, or restart the agent session, show approval
cards. It reads and writes tasks through the milepost MCP tools. A Codex chat runs in a read-only sandbox and asks for nothing, so it gets the same milepost tools without a card and none of the delete or restart tools. Chats are kept in
the list: you can rename or delete them, and a message to a stopped chat
resumes it. The search box above the list narrows it as you type, matching a
chat's title, its task ID or the text of the conversation (also on the "Ask
about milepost" list). The conversation, approvals, usage meters and notifications work as
in the Agent tab. It needs the same setup as agent sessions.

Where the browser has speech recognition (Chrome on a Mac or Android), the question
form and the message box of a chat or an agent session have a "Dictate" button
that types what you say into the field, in the browser's language. It never
sends: stop it and press Send yourself. Chrome sends the audio to Google's
recognition service.

A project without a repository path, such as the inbox, can use Ask too. Its
chats run in an empty directory of their own (`ask-chat/<project ID>` in the
data directory) and work with the project's tasks only. When the project lists no
runner either, its chats run on the machines of "Default runners", if any are set.
This is how an idea
filed in the inbox is worked out in its Ask tab. While a chat about an inbox
task is open (not stopped, failed or marked done), the server does not sort
that task on its own; "Sort" still works. When a task moves to another
project, its chats move with it and continue there.

You can also ask about one task: open the Ask tab in the task detail (press
`q`, or use the button on a Refine objection). The chat
knows the task, can comment on and update it, and does not start work. It
cannot move the task to In Progress or overwrite a title or body while a Refine
proposal is running or waiting to be applied. Each row of "Open questions" and
"Ask during work" has
an "Ask" button that opens the tab with that question filled in, so the agent
explains what it asks, compares the options and recommends one. Once you decide, it replaces the
blank in the description with your answer. It does not fill the blank before that. The chat appears in the project's Ask list
with the task ID.

A chat that runs on a runner can do this for its own task in every project, also
in one that does not list the runner, such as the inbox. The other tasks of such
a project are read-only for it: it cannot change, comment on or link them. It can
create tasks in the inbox.

### Undertakings

An undertaking is work that is studied for days or weeks before code is
written, often across several repositories: understanding the problem,
splitting it, asking people, deciding, then handing implementation to the
projects involved. In milepost it is one task with children, and its Ask chat is
where the work happens.

- **Where to keep them.** Any project works, with or without a repository.
  To keep notes in git, create the project without a repository path and use
  "Create repository" in its settings for a record repository. Leave agent
  auto start off there.
- **Children in any project.** A task's parent may be in another project.
  Study, question and decision items stay in the undertaking's project.
  Implementation and prototype tasks go in the project of the repository they
  change, with the undertaking (or one of its items) as parent, and follow the
  usual agent session, auto start and merge flow. Set the parent with the
  Parent chip in the task detail, `milepost task create -p DEMO "..." --parent
  PLAN-1`, or `parent` of the `create_task` MCP tool. `blocks` links may cross
  projects too: an open prerequisite in another project keeps auto start from
  starting the dependent task, without affecting its branch. Once the last
  open prerequisite is closed, the dependent task starts in the next auto start
  window, or right away when its project has "Also start a task outside the auto
  start hours when its prerequisite is finished" on.
- **The map.** The Children section of the task detail lists every task below
  the task, indented, with the status, the full ID and the one-line summary,
  and counts by status category next to the heading. Rows open in their own
  project.
- **The summary.** Every task has a one-line Summary under its title (CLI
  `--summary`, MCP `summary`). Use it for what the map row should say: who
  was asked what while the item is Waiting, or what was decided and why once
  it is Done. The full question, the answer and the discussion go in
  comments.
- **The conversation.** Open the Ask tab of the undertaking's task, even while
  it has no children. On every start and resume the chat reads the map (up
  to 200 lines) into its instructions, and it can read the repositories of the
  projects in the map. It splits the task into children, records questions and
  decisions as above, and links dependencies as the conversation goes. It is
  told not to move items to In Progress (only the chat's own task is refused
  by the server): start an agent session on an implementation task for that.

### Launching a project from an idea

An idea filed in the inbox (or any project without a repository) can become a
project of its own in the same Ask chat, with one task that builds a first
version (PoC). The form of such a task's Ask tab says so.

1. Talk the idea through in the task's Ask tab until the scope of a first
   version is clear.
2. Ask the agent to make it a project. It proposes three names (prefix and
   name) and asks you to pick one, then lists what it will create and asks you
   to confirm.
3. It calls the `create_project` MCP tool: a new project with a local git
   repository (`git init` in the repos directory, no remote, local merge) and
   Refine auto start and Agent auto start turned on. The repository is on the
   server's machine or on the first default runner that is online. When none is
   online the project has no repository until one is back, and the auto starts
   stay off until you turn them on in its settings. When the chat itself runs on
   a runner, the repository is on that machine. It moves the idea task
   there (the chat moves with it) and creates one launch task in Todo as its
   child. The launch task holds what was learned, the PoC scope and its done
   condition: the scope runs end to end and is merged, and the final comment
   says how to run it and lists what you should check. No check tasks are
   created. The idea task's summary names the project and the launch task.
4. Press Start agent on the launch task, or let Agent auto start pick it up in
   its hours.
5. Once the PoC runs, tell the idea task's Ask chat. It first asks whether to go
   on, change direction or stop, records your decision, and splits the full
   build into tasks only when you go on.

No GitHub repository is created: add a remote yourself when you want one. Agents
call `create_project` only when you ask for a project. On a runner it works in Ask
chats only, and an agent session of a task is refused.

### Ask about milepost

To ask how to install, configure, deploy or use milepost itself, open "Ask about
milepost" from the Help section of Preferences or from the command palette. The
chat belongs to no project and has its own list. It runs in an empty directory
of its own (`help-chat` in the data directory), so it cannot read your
repositories. It cannot call any milepost tool except `get_usage_docs`, which
returns the documents embedded in the running binary, so the answers match the
version you run. Bash and the file editing tools are removed, and no approval
card is shown. It uses the same `[agent]` backend and model settings as Ask.
