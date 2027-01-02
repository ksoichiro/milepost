# milepost: agent runners on other machines

Status: built. The owner settled the points in section 2 on the task.
Slices 2 to 6 of section 13 are built: the interfaces with the Local Runner
behind them (`internal/runner` lists where each one lives), the queue, runner
registration, `milepost runner`, Refine and the other AI jobs, agent sessions
with Ask, merge, cleanup and disk, and the web UI. Slice 7 brought the user
documents and the launchd agent of a runner. Running the server on a cloud host
is not part of this design any more and gets one of its own.
Sections 5.7, 6.1, 6.2, 7.7, 8.5 and 11.1 have what building them settled.
Section 13 lists the delivery slices.

## 1. Intent

Today the server starts `claude`, `codex`, `git` and `gh` itself, so it has to
run on the machine that holds the repositories and the AI sign-ins. This design
separates the two. The server keeps the tasks and decides what should run. A
**runner** is the place where it runs. With that split the server can live on a
small cloud host while the owner's machines do the work, and the tracker stays
usable while those machines are asleep.

### Goals

- The server starts and works on a host with no `claude`, `codex`, `gh` or
  repository. Viewing, creating and editing tasks never needs a runner.
- Refine, Ask, agent sessions, the other AI jobs, and the `git` and `gh` work
  around them can run on another machine.
- Work requested while no runner is online waits and runs later. Waiting and
  running work can be canceled.
- A restart of the server, a dropped connection or a lost runner neither runs a
  job twice to completion nor loses a session's log.
- AI credentials, `gh` credentials and the development environment stay on the
  runner.
- A project with no runner setting behaves exactly as before, with no change to
  its configuration.

### Non-goals

- Another database, Redis or any other queue service. The queue is a table in
  the same SQLite file, and only the server opens it.
- Kubernetes, containers per job, or starting runner machines on demand.
- Several users, or runners owned by someone else.
- Moving a started agent session to another runner.
- Updating a runner from the web UI. The updater keeps updating the server only.
  (Changed later: the [web update design](2027-01-01-milepost-web-update-design.md)
  makes runners follow the server.)

## 2. Decisions by the owner

| Topic | Decision |
| --- | --- |
| Connection | Tailnet only. The server is not exposed to the internet. |
| Runners per project | Several, in priority order. The next one is used when the ones before it are offline. |
| Refine and AI jobs on a lost runner | Run again automatically. |
| Agent sessions on a lost runner | Not run again. The owner continues one by sending a message, as today. |
| Preview | The browser opens the runner machine's own Tailscale URL. |
| Cloud service for the free tier check | Moved out of this design. Slice 7 covers a runner on another host than the server and the documents. |

## 3. Overview

```mermaid
flowchart LR
  B[Browser, CLI] -->|HTTPS, tailnet| S
  subgraph Server host
    S[milepost server run] --- DB[(SQLite)]
    S --- L[Local Runner, in process]
  end
  subgraph Runner machine
    R[milepost runner run] --> J[claude -p, codex, git, gh]
    R --> H[milepost agent host]
    H --> C[claude or codex session]
    P[Preview servers]
  end
  R -->|register, claim, heartbeat, results| S
  H -->|events, commands| S
  B -->|preview URL| P
```

Every connection between the two goes from the runner machine to the server.
The runner needs no open port and the server needs no address for it.

- **Local Runner**: the code that runs work on the server's own machine, as it
  does now. It always exists, has the fixed ID `local`, and cannot be deleted.
- **Remote runner**: a `milepost runner run` process on another machine,
  registered by the owner.

The server keeps all orchestration: which prompt inputs to use, when to switch
backends, what to write on the task, whether the merge gates pass. A runner
executes one operation at a time from a closed list (section 6) and reports the
result. It never sees the database and never decides what comes next.

### Local projects take the existing path

A project whose runner list is empty uses the Local Runner directly, with the
code path it has today: no queue row, no lease, the same process handling. Only
projects that list at least one remote runner go through the queue. When such a
list also contains `local`, a worker inside the server claims from the queue
for `local` under the same rules as any other runner.

This keeps the risk of the change away from the single-host setup, at the price
of two paths. They share one interface, so the callers in `internal/refine` and
`internal/agent` do not know which one they use (section 13, slice 2).

## 4. Data

All tables are new except where noted.

| Table | Content |
| --- | --- |
| `runners` | `id`, unique `name`, token hash, enabled flag, protocol number, milepost version, OS and architecture, `instance_id`, capabilities (JSON), reported previews (JSON), `last_seen_at`, `created_at`, `revoked_at`. The migration adds the row `local`. |
| `runner_enrollments` | Hash of a one-time code, runner, expiry, used time. |
| `project_runners` | Project, runner, position, `repo_path` on that runner, result and time of the last path check. |
| `runner_jobs` | See section 5. |
| `runner_work` | One row per AI run that uses the queue, with what a restarted server needs to go on with it. See section 6.1. |
| `agent_rate_limit_snapshots` (changed) | `runner_id` joins the primary key, `local` for the existing rows. Each machine signs in to its own account. |
| `runner_session_tokens` | Token hash, session, runner, created and revoked time. |
| `runner_cleanups` | Runner, worktree path, branch, reason. It has no foreign key to the task, so cleanup survives deleting the task. |
| `agent_messages` | Messages the owner sent to a remote session: waiting, delivered or withdrawn. |
| `agent_sessions` (changed) | `runner_id`, `local` by default, so every existing session belongs to the Local Runner. |

`projects.repo_path` stays and means the path for `local`. It keeps its check
that the directory exists on the server. A path in `project_runners` cannot be
checked by the server, so the runner checks it (operation `repo.check`). Saving
is allowed while the runner is offline, and the setting shows "Not checked yet"
until it answers.

Several checks today read `projects.repo_path` as "this project can run agents".
On a cloud server that column is empty for every project. They all change to one
predicate, "the project has a path on at least one runner in its list, or a
`repo_path` when the list is empty":

- in the store: the start of a session, the candidates of auto start and of
  automatic Refine, and saving the two automatic settings,
- outside it: the `os.Stat` calls in auto start, in the Refine manager and in
  `prepareStart`. For a remote runner they become the runner's own check.

A Refine run with no path runs in an empty directory today, without saying so.
With a runner list and no usable path it fails with the reason instead.

Work that has no project repository (AI search over all projects, Inbox sort,
help, model checks) uses a server-wide **default runner list** in Preferences.
It is empty at first, which means `local`, and such work runs in an empty
directory on the runner.

`agent_sessions.host_pid` is written only for `local`. The server never signals
a process of a remote session. A PID from another machine would name an
unrelated process on this one, so the remote path has no way to pass a PID in.

## 5. Job queue

### 5.1 States

```mermaid
stateDiagram-v2
  [*] --> waiting
  waiting --> running: claim
  running --> succeeded: result accepted
  running --> failed: error reported
  running --> waiting: lease expired, may run again
  running --> failed: lease expired, may not run again
  waiting --> canceled: cancel
  running --> canceled: repeatable only, confirmed or lease expired
  failed --> succeeded: late result of a one-shot job
  succeeded --> [*]
  failed --> [*]
  canceled --> [*]
```

A `runner_jobs` row holds: `id`, a unique `key`, `kind`, `class`, project, the
pinned runner if any, payload, state, number of claims, claiming runner, hash
of the claim token, `lease_until`, `cancel_requested_at`, result, error, and
times. Payload and result are kept until the work that owns the job has reached
its final state, because a resumed run reads them again (section 5.4). Then they
are cleared together, and the rows are deleted after 7 days.

### 5.2 Who may claim

Eligibility is decided when a runner asks, not when the job is created, so
nothing has to be reassigned when a runner goes away. In one transaction the
server gives runner R the oldest waiting job for which all of these hold:

1. R is enabled and not revoked.
2. R has the tool the job needs (for example `codex`) and speaks a protocol
   the server supports.
3. If the job is pinned, it is pinned to R. Nothing else is asked: a session
   that started on the second runner keeps its merge and cleanup there after the
   first one is back, and also after the runner left the project's list.
4. If the job is not pinned, R is in the list of the job's project (or in the
   default list) with a path when the job needs one, and every runner before R
   is offline, disabled, or fails point 2.

A busy runner is still online, so its jobs wait for it. The owner asked for a
fallback when the first runner is offline, not for load balancing.

A runner is **online** while its last heartbeat is less than 60 seconds old.
The server checks this every 5 seconds and wakes the waiting claim requests when
a runner goes offline, so the next one in the list takes over within about a
minute.

### 5.3 Leases

A claim returns a random claim token and a lease of 60 seconds. The runner
sends a heartbeat every 15 seconds with the jobs it holds, and each heartbeat
extends their leases. Reports carry the claim token. A report with a token that
is no longer current gets 409 and changes nothing, so at most one result is
accepted however many times a job was started.

A runner that cannot renew for the length of the lease stops the job's process
group itself. It compares wall clock times, because a laptop that slept has a
monotonic clock that did not move. A short overlap of two runs is therefore
possible, two accepted results are not.

What happens when a lease expires depends on the kind:

- **Repeatable** kinds only read. The job goes back to `waiting`. After three
  claims it fails with "The runner was lost three times".
- **One-shot** kinds change something (create a worktree, merge, push, start a
  host). The job fails with "The runner was lost while this ran. It may have
  finished". When the runner is back, a late result of a one-shot job is still
  accepted once, with the claim token it was given, because it describes
  something that happened. If the runner has no result either, the server asks
  it with a pinned read: the pull request state or branch for a merge, the
  worktree list for `worktree.*`, the directory for `repo.create`, the live hosts
  for `session.*`. A worktree nobody owns becomes a `runner_cleanups` row. The
  same step is offered again only after this read.

### 5.4 Restarts

- **Server**: rows and leases are in SQLite. At startup the server moves every
  `lease_until` and `last_seen_at` that was still valid when it stopped to one
  lease length from now, so its own downtime never counts against a runner. To
  know when it stopped, it records the time every 15 seconds.
- **Work that spans several jobs**: a Refine run is up to five CLI runs with
  server logic between them. Each job has a `key` made of the owner of the work
  and the step, for example `refinement/<id>/run/1`. Enqueueing an existing key
  returns the existing job. After a restart the server runs the orchestration
  again from the start, and each step that already finished answers from its
  row. Refinements, analyses, relation scans, AI searches and Inbox sorts that
  use the queue are resumed this way. Those on the direct local path are still
  marked failed at startup, as today.
- **Start, finish and merge** are goroutines today, and their `agent_jobs` rows
  are marked failed at startup. For remote runners the row also stores the step,
  the steps use job keys in the same way, and the startup pass leaves these rows
  alone and resumes them. A start may therefore wait for a runner overnight and
  across a deploy. Its 30 second start limit counts from the claim.
- **Runner**: results are written to a spool file and removed when the server
  has accepted them. A runner process picks a new `instance_id` when it starts
  and sends spooled results before its first heartbeat. Jobs held by the
  earlier instance are then treated as lost at once.
- **Runner stopped on purpose** (`SIGTERM`): it stops claiming, stops its AI
  jobs and hands them back, waits up to 30 seconds for one-shot jobs, and leaves
  agent hosts running.

### 5.5 Cancel

A waiting job is canceled at once. A running job can be canceled only when its
kind is repeatable. A merge that has begun is not interrupted, as today. For a
running job the server sets
`cancel_requested_at` and answers the runner's open claim request with the job
ID, so the runner hears about it immediately instead of at the next heartbeat.
The runner stops the process group and confirms. When it is offline, the job
becomes canceled when the lease expires. A result that arrives after the cancel
request is dropped.

Canceling a start that still waits deletes the session that never ran, and the
task returns to the status it had. Canceling after the worktree exists goes
through the present path for an abandoned start, with the cleanup on the runner.

### 5.6 Classes

A runner takes work in two classes with separate limits, so a long Refine run
does not delay a merge: `ai` (2 at a time by default) and `ops` (4). Agent
sessions are limited by neither. The auto start setting `max_working` keeps
counting across all runners, and the owner can set a limit per runner on the
server ([session limit and load](2027-01-01-milepost-runner-capacity-design.md)).
`runner.toml` has no key for it.

### 5.7 Settled while building the queue

- A runner in a project's list without the path a job needs is passed over. It
  does not hold the job back from the runners after it.
- A one-shot job that was given up and is later handed back did not happen. Its
  error becomes "The runner stopped before this ran", and it stays failed.
- A repeatable job whose lease ends on the runner's side is stopped and handed
  back, which does not count as a loss.
- A result the server refuses (over 8 MiB, or not valid) is replaced by a
  failure report with the reason. Without that the runner would send it forever.
- Log data travels as base64, so bytes that are not UTF-8 survive. One claim's
  log file ends at 64 MiB.
- The startup grace takes the last heartbeat of `local` as the time the server
  stopped. The same grace applies after the server's machine slept.
- A revoked runner leaves `milepost runner list`. It stays in the lists of the
  projects that name it, marked as revoked, until the owner removes it there.
- `runner add --new-code` issues another code for a runner that exists. The old
  token works until the code is used. Registering again keeps `max_ai` and
  `max_ops` that the owner set in `runner.toml`.
- `project update --runner local` names the server's own machine. It takes no
  path, since that is the project's `repo_path`. `--runner ""` clears the list.
- The endpoint for images of a job comes with slice 4, which has the first job
  that needs one.

The model in `docs/tla/RunnerJobs.tla` covers sections 5.1 and 5.3 to 5.5.

## 6. Operations

The payload of a job is a typed struct per kind. There is no kind that runs a
command given by the server as text. The one place where configured text is run
is the project's merge check command, which is a project setting and runs in a
worktree as it does now.

`terminal.open` is the one exception to the spirit of this rule. Its job has no
command either, only a directory, but it starts a shell that the owner then
types into from the web UI. The keys do not go through the queue: the shell's
own host process connects out to the server for them, so the runner still opens
no port. Only the server token opens a terminal, never a runner or session
token. See `2027-01-02-milepost-terminal-design.md`.

| Kind | Class | Repeatable | What it does |
| --- | --- | --- | --- |
| `ai.*` (refine run, difficulty, blank check, model check, analysis, relation scan, search, sort) | ai | yes | One CLI run. The runner builds the prompt from the typed input. |
| `repo.check`, `git.read.*` | ops | yes | Path check, branch list, graph, merged branches, changed files, file content, diff size. |
| `gh.read.*` | ops | yes | Pull request state, checks, merge commit. |
| `probe.*` | ops | yes | CLI versions, Codex models, usage. |
| `gh.merge`, `gh.rerun`, `git.merge` | ops | no | The merge steps of today, behind the same gates on the server. |
| `terminal.open` | ops | yes | Starts the host of a terminal in a worktree or repository. Protocol 6. |
| `check.merge` | ops | yes | Test merge and check command in a temporary worktree. |
| `worktree.create`, `worktree.clean`, `worktree.remove`, `repo.create` | ops | no | Worktree and repository changes. |
| `disk.report` | ops | yes | Worktree sizes and free space. |
| `session.launch`, `session.stop` | ops | no | Start or stop an agent host. |

A job that reads the repository for Refine takes its snapshot (fetch and
archive of the default branch) on the runner, into a temporary directory there.
Attached images are not part of a payload. The runner downloads them by ID from
an endpoint of the job it holds.

Reads that a screen waits for use the same queue. The request waits up to 20
seconds. When no eligible runner is online it answers 503 at once with the
reason, and the screen shows that reason in place of the data. Nothing is
cached for this in the first version. Pull request states already stored in
SQLite are shown as now, with the time of the last check.

Some of today's calls sit inside requests that must not need a runner:

| Call today | With no runner online |
| --- | --- |
| Blank check when an agent creates or edits a task | Skipped at once, the text is saved as written. |
| Origin URL in the project list | Stored with the path check and read from there. |
| Merged view, merge review, branch list and graph | The view says which runner is offline. The rest of the page works. |
| Pull request refresh when a task opens | Shows the stored state, does not wait. |
| Delete a task, abandon a start | Done at once on the server. The worktree goes to `runner_cleanups` and is removed when the runner is back. |

Run logs of AI jobs are sent while the job runs, by offset, and stored in
`refine-logs` on the server like local ones, one file per claim.

### 6.1 Settled while building the AI jobs

**Where work goes.** Refine, analysis and relation scan follow the runner list of
the project. AI search, Inbox sort, the blank check of an agent's text and the
check of a refine model follow the default list. An empty list keeps the direct
path on the server, which writes nothing to the queue. The model of agent
sessions is checked where the refine models are.

**What the screens offer.** `GET /api/v1/refine/status` answers by the same choice
as the start, for each backend. With `?project=ABC` it follows the list of that
project for `ai.refine`, and a runner that is offline counts, because the run
waits for it. The Refine button and its backend menu read this. Without the
parameter it follows the default list for `ai.model`, and the runner has to be
online, because the owner waits for the check. The refine model fields in
Preferences read this. `runner_list` says that a list decided. Without one the
CLIs of the server decide, as before.

**Kinds.** `ai.refine`, `ai.difficulty`, `ai.blanks`, `ai.model`, `ai.analyze`,
`ai.relate`, `ai.translate`, `ai.judge`, `ai.sort_read` and `ai.sort`. The tool a
job needs is its backend. Only `ai.refine` needs a path, and it always needs one:
with a runner list and no path in it Refine is refused with the reason, and does
not run in an empty directory. The kinds need protocol 2. A runner that speaks 1
keeps its probes and is passed over for them.

**The server decides, the runner runs.** The timeout and the models are the
server's settings and travel in the payload. `[sort] read_tools` and
`codex_read` are read from the configuration of the runner, because they widen
what a CLI may do on that machine. A failure with a kind (usage limit, not signed
in, timeout) is a successful job whose result holds the error, so the server can
act on the kind. A failed job means that the runner could not run the step.

**Resuming.** The table `runner_work` has one row per piece of work that uses the
queue, keyed like its jobs (`refinement/<id>`). It holds what the first run knew
and a second one could not find out again: the text the run started from, the
backend, the backends left to switch to, whether it was automatic, and the
number of the attempt. A backend switch writes the row before it changes the
Refinement, and a resume starts at the attempt the row names, so it cannot take
another path because a usage limit has passed meanwhile. The startup pass that
fails direct work leaves rows named there alone. The row and the jobs go when the
work is final.

**Waiting.** A piece of work does not hold one of the server's `max_concurrent`
slots, since the runner has its own (`local` has as many as `max_concurrent`).
Automatic work of a project that no runner can take now is passed over, and does
not use up the number of runs that one tick may start. The run counts as started when its first job
is claimed. When no runner in the list could ever take the job (all revoked,
without the tool, or removed from the list), the work fails with that reason
instead of waiting for nothing.

**Cancel.** Stop on a Refine run cancels its job, waiting or running, and records
the run as stopped without waiting for the runner. Analyses, relation scans, AI
searches and Inbox sorts have no Stop of their own. Canceling their job
(`milepost runner cancel`) ends them with the reason "Canceled".

**Usage limits.** The stored limits have a runner column, and so does the
server's memory of a backend that reported its limit. A `probe.usage` of a runner
stores what it read. Automatic work looks only at runners that are online.
The screens show the usage per runner, see section 7.1 of
`2026-11-01-fuda-agent-usage-design.md`.

**Images.** A payload lists the images that the run shows. The runner may fetch
those and no others, while it holds the job.

### 6.2 Settled while building the operations of sessions

- The kinds need runner protocol 3. A runner that speaks 2 keeps its probes and
  AI jobs and is passed over for them. `git.read.merged_files`, the files a
  merge commit brought into the main branch, came later and needs protocol 4, and
  `git.read.worktree_files`, every file of a worktree, needs protocol 5.
- They name their paths themselves, because a session stays at the path it began
  with when the runner list changes. Only `worktree.create` can take the path of
  the runner that claims it.
- An operation that fails for a reason the server acts on (uncommitted changes,
  a branch that moved, a missing base) is a successful job whose result holds the
  error and its kind, as with the AI jobs.
- A call either belongs to a piece of work (a start, a finish, a merge) or
  somebody waits for it at a screen. A call of a piece of work waits for its
  runner as long as it takes. Its job key is made from the work, the kind and the
  content, so running the work again from its beginning finds the answers it
  already has. A call for a screen makes a job that is dropped when nobody waits
  any more, also after a restart of the server.
- A read for a screen ends after 20 seconds. For a change, only the wait for a
  runner to take it is limited: once it has begun, it is waited for.
- A one-shot job that is lost is offered up to three times, to the runner that
  was lost. Before each new try the server asks that runner something. It reports
  its old results before it takes work, so a late result has arrived by then and
  wins. Most operations can be repeated safely. The others are looked at first:
  the branch in main, the state of the pull request, the hosts that run.
- `worktree.create` writes the name of its work into the git configuration of
  the branch before it makes the branch. A second try removes what the first one
  left, since nobody was told about that worktree.
- A runner writes down each agent host it starts, with the process ID and start
  time. It signals a process only when both still match.
- `session.launch` for a session that has ended fails at the claim. The runner
  never sees it, and no token is made.

### 6.3 Creating a project's repository

"Create repository" and the MCP tool `create_project` make the repository on the
machine that will work on the project, not always on the server's disk.

- The target is the first runner online in Default runners. A project without a
  repository has no runner of its own yet, so nothing else could name one, and
  neither the button nor the tool asks for it.
- With no default runners, or when `local` comes first among those online, the
  server makes it as before and sets `repo_path`. `local` counts as online here
  even without its worker, because the server does this step itself.
- On another machine the job `repo.create` runs. When it succeeds, the server
  adds that runner with the returned path to `project_runners` in the same
  transaction, asks for the path check, and switches the project to local merge
  when there was no URL. `repo_path` stays empty.
- With none of them online the job waits, as in section 10, and the request
  answers at once. Any runner of the default list may then take it. The project
  has `repo_creation` with the state, the runner and the reason until the
  repository is there. A request to a runner that is online waits up to 90
  seconds, and a clone that takes longer goes on without it.
- A failure leaves the project's settings as they were and keeps the reason in
  `repo_creation`. The same holds when the owner gave the project a path or a
  runner while the job ran: the reason names the directory that was made.
- "Has a repository" means a `repo_path` or a path on a runner. It decides the
  409 of the API and whether the settings show "Create repository". A second
  request while one waits or runs is a 409 too.
- `create_project` turns the auto starts on only when the repository is there.
  Otherwise its answer says which runner it waits for and that they are off.
- Cloning again when the directory is missing covers only a repository on the
  server's own machine. On a runner the path check reports the missing directory
  and the owner clones it there.
- An Ask chat on a runner gets the repository on its own runner, whatever
  Default runners say (section 8.2). The job is pinned to that runner, and the
  new project lists it and nothing else.
- Any other agent session on a runner cannot create projects or repositories.

## 7. Agent sessions

### 7.1 Start

```mermaid
sequenceDiagram
  participant O as Owner
  participant S as Server
  participant R as Runner
  participant H as Agent host
  O->>S: Start agent
  S->>S: Session (starting), job worktree.create
  R->>S: Claim
  S-->>R: Job and claim token
  R->>S: Worktree path, branch
  S->>S: Pin session to the runner, job session.launch
  R->>S: Claim
  S-->>R: Job and session token
  R->>H: Start, detached
  H->>S: Fetch start parameters (new host token)
  H->>S: Events, commands (as today)
```

The runner that claims `worktree.create` becomes the session's `runner_id`, and
all later jobs of the session are pinned to it. The worktree, the CLI's own
conversation files and any unpushed commits are there, so nothing else can
continue the session. `session.launch` fetches nothing from other runners.

The host is the existing `milepost agent host` process. It talks to the server
directly, over the endpoints it already uses, so it survives a restart of
`milepost runner run` in the way it survives a restart of the server. What
changes for a remote one:

- It authenticates with a session token (section 8.2), not the server token.
- `X-Milepost-Host-Token` is mandatory. The server accepts an empty one from
  hosts older than that header, and this exception stays limited to `local`.
- It reports the highest sequence number in its spool when it fetches its start
  parameters. The server reads that from the spool file for local sessions.
- It downloads images over HTTP into its own spool directory.
- Paths in the start parameters (`worktree`, the extra directories of a project
  chat) are paths on the runner, from `project_runners`. A project without a
  path on this runner is left out, like a missing directory today.

Local files that a project copies into new worktrees come from the main checkout
on the runner.

### 7.2 A stacked start

A task that starts from the branch of an unfinished prerequisite needs that
branch. The runner uses the local branch when it has it and `origin`'s
otherwise. When neither exists the start fails and names the runner that holds
the branch, so the owner can push it or start there.

### 7.3 When the runner is away

The heartbeat lists the sessions with a live host. From this the server derives:

| Situation | Session |
| --- | --- |
| Runner offline | Keeps its state and shows "Runner offline since ...". The host may still be working, so this is not a failure. |
| Host lost the server | Keeps working, spools events, and sends them in order when it reconnects. |
| Runner online, host missing from two heartbeats in a row | Stopped or failed, as when a local host dies. A message continues it. |
| Message to a session on an offline runner | Stored in `agent_messages`. While the host still polls the server it is delivered at once. Otherwise it waits until the host or the runner is back, and can be withdrawn until it is delivered. |
| Runner never comes back | The owner chooses Finish, then starts a new session. Unpushed work stays on that machine. |

An offline runner does not mean that its agents are out of reach. Stopping
`milepost runner run` leaves the hosts running, and they talk to the server
themselves. A message waits only when the host cannot be reached either: the
machine sleeps or is disconnected, or the host has ended and only the runner can
start a new one.

Commands to a host live only in memory today and are dropped when no host
acknowledges them in time. A stored message is handed to the host as such a
command and marked delivered on its acknowledgement. The host remembers the IDs
it has taken, so a repeat does nothing. Whether the worktree still exists when a
session is resumed is checked by the runner in `session.launch`.

Finishing an offline session ends it on the server and ends its token. If the
host is still alive it must learn that on its next request. The host endpoints
therefore answer an ended or revoked session token with 410, not 401: the host
treats 401 as a passing error and would go on forever. As a second guard the
host of a remote session exits when it gets 401 five times in a row. The
worktree goes to `runner_cleanups` until the runner returns.

A stop request goes to the host as a command, as now. `session.stop` is the
fallback for a host that does not react: the runner signals a process it started
and still recognizes by PID and start time.

A host that was killed reports nothing, so with the stop request the server asks
the runner for its live hosts. When the runner does not list the host, or
`session.stop` has ended it, an idle session is stopped at once instead of after
the silence of the table above, and the stop command is withdrawn so that the
next host does not get it.

### 7.4 Merge, pull requests and cleanup

`gh` operations need only a signed-in `gh`, so any runner of the project may
claim them. Operations on a worktree or a local branch are pinned to the
session's runner. The gates of the gated auto-merge stay on the server and get
their facts through read operations. Watching a pull request pauses while no
runner can be asked, and the time spent paused does not count toward its limits.

A project that merges locally has its main branch in one main checkout. Two
runners would each merge into their own copy. Such a project can list only one
runner, and the API answers 422 for a second one, or for a switch to local merge
while several are listed.

Worktree cleaners, the Disk screen and the removal of old host files work per
runner. The runner receives the retention settings with the heartbeat reply and
removes old files itself. Disk shows one group per runner.

### 7.5 Agents that match a project by path

The CLI, the hook and `milepost agent guard` find the project of a checkout by
`repo_path`, and the MCP instructions tell agents to do the same. A request with
a session token gets the path of that session's runner in `repo_path`, so agents
and the instruction text need no change. For a CLI used by hand,
`list_projects` also returns the paths of the other runners, and the CLI matches
against all of them. When two projects match, the one listed for the runner
registered on this machine wins.

### 7.6 Previews

`make preview` on a runner machine works as it does on the owner's machine: its
own proxy and its own `tailscale serve` address. The runner reads the preview
registry of its machine and reports worktree and URL with the heartbeat. The
registry holds the path with symlinks resolved, so the runner reports a worktree
under its `worktree_dir` the way sessions record it: the server compares the two
and cannot resolve links on another machine. The server uses these for the preview link of remote sessions and accepts only
`https` URLs. Nothing is proxied through the server.

### 7.7 Settled while building the sessions

- A finish, a merge and an auto-merge of a project on Remote Runners save their
  plan in the agent job before the first call. After a restart the server runs
  the plan again from the beginning. Calls that were answered before are not made
  again, and the closing comment is written once.
- A merge from the web UI is an agent job of the kind `merge` in such a project.
  The request waits for it. When the server restarts in between, the merge goes
  on and a failure is reported as a comment on the task.
- Merging needs the runner, and waits for it. Removing worktrees and branches
  does not: a finish ends the session and its token at once, and what could not
  be removed goes to `runner_cleanups`. The closing comment names those paths.
- The cleaner asks each runner with open cleanups every 30 seconds. A worktree
  with uncommitted changes stays there, and a comment on the task names it.
- Restart and Rewind need the runner of the session and answer 503 when it is
  away. They change nothing in that case.
- Only a session on `local` stores a process ID, and only such a process gets a
  signal from the server.
- Auto start counts running sessions per runner and starts a task only when a
  runner can take it now. Auto resume waits for the session's runner without
  using up a try.
- Merged checks, merge reviews and the branch graph read the repository of the
  runner that has the work. When it is away they say so and show no state.
- A chat without a project (help) follows the default runner list. The runner
  gives it an empty directory. So does an Ask chat of a project that has
  neither a runner list nor a repository path, such as the Inbox: nothing ties
  it to the server, and on a server without agents it could not start at all.
  Each of these Ask chats has a directory of its own, and it stays there when
  its task moves to a project with a repository.
- A server without `claude` and `git` still starts sessions of projects that
  list a runner with them. A project that runs on the server itself gets the
  reason, and auto start passes it over.
- The path check also reads the origin of the repository, so that `repo_url` in
  the project list is there when only a runner has the checkout.
- Revoking a runner stops its sessions with the reason "Runner revoked" and
  withdraws the messages they had not taken. Restart, Rewind and a message
  answer 409. A finish names the worktree that stays on that machine.
- Old host logs and spools of a runner go by age alone, with the retention the
  server sends in the heartbeat reply. Events that a host could not deliver
  within that time are lost with the file.
- Disk has groups only when the server's machine is not the only one. A runner
  that does not answer has the reason in place of its list, and the others are
  still shown.
- The runner reports its previews with the heartbeat. The server stores the
  `https` ones, and a remote session links to the one of its worktree.
- Stop on a session whose start still waits withdraws the start: the session is
  removed and the task gets its earlier status back.

## 8. Authentication

### 8.1 Runner token

The owner adds a runner in the web UI or with the CLI and gets a one-time code
that is valid for 10 minutes. `milepost runner register` exchanges the code for
the runner token and writes it, the server URL and the name to
`~/.config/milepost/runner.toml` with mode 0600. The command reads the code from
standard input so that it does not end up in the shell history or the process
list. The server stores only hashes of the code and the token.

The runner token opens the runner endpoints and nothing else. It is a separate
authentication path in the server, not a second value of the server token.
Revoking a runner takes effect on the next request:

- its session tokens end, and its sessions are marked stopped with the reason
  "Runner revoked", and cannot be continued,
- repeatable jobs that are not pinned go back to the queue,
- pinned and one-shot jobs fail with the same reason,
- its `runner_cleanups` rows are closed. Finish works on such a session without
  the runner and names the path that is left on that machine.

Runners can be added only when the server has a token, the same condition agent
sessions have today.

### 8.2 Session token

An agent uses the milepost API from inside its session: the MCP server, the
hook and the CLI. On one machine these use the server token, which is readable
there anyway. On a runner it must not be needed, so each launch gets a session
token. It opens:

- the host endpoints of its own session, and a restart of that session,
- reading projects, tasks, comments, images, labels, statuses, types, milestones
  and search,
- creating and editing tasks, comments, links, milestones, pull request links
  and branch records in projects that list this runner,
- creating tasks in the Inbox,
- for an Ask chat about a task, updating that task (its status included),
  commenting on it and uploading the images of both, also in a project that does
  not list this runner, such as the Inbox. The owner chose the task by opening
  the chat on it, and the chat is told to keep it up to date. The other tasks of
  that project, links, and changing or deleting a comment stay closed,
- for an Ask chat of a project, launching a project (below), and moving the task
  the chat is about to a project that lists this runner, also from a project
  that does not, such as the Inbox.

Everything else is closed: changing projects, settings, tokens, runners,
updates, backups, session starts, merges. Project settings are closed because
they hold the merge check command, which is run by a shell, and the switches for
auto start. The list is written as method and path in the server, so a new
endpoint is closed until someone adds it. The MCP tools that are refused on a
runner, such as the one that deletes tasks, answer with the reason.

**Launching a project.** An idea is often talked through in an Ask chat, and
with a server that has no agents every such chat is on a runner. So that it can
end in a project, `POST /api/v1/project-launches` does what `create_project`
needs and nothing more: it creates the project, makes a new local repository and
turns on the two auto starts. The MCP tool calls it on every machine.

- The request has the prefix, the name, the description and the refine language.
  No other setting can be given, so the merge check command and the existing
  projects stay out of reach. The general endpoints to create a project, change
  one or make a repository remain refused.
- Only an Ask chat of a project may call it. A task session and a help chat are
  refused, because creating a project is something the owner agrees to in a
  conversation.
- The repository is made on the runner of the chat. The project has to list that
  runner for the chat to move the idea task there and to create the launch task.
  `local` is never added, so an agent on a runner does not start work on the
  server's machine this way. What starts on its own in the new project runs
  where the chat already runs.
- The steps are not one transaction. When the project exists but a later step
  failed, the answer is still 201 and names the step and the reason in
  `incomplete`. With `repo_creation` in the project the repository is not there
  yet and the auto starts stay off. The project does not list the runner until
  then, so the idea task cannot move before that.

- The session comes from the token. A different `X-Milepost-Agent` or
  `X-Milepost-Host-Token` session is refused.
- The token does not open `/mcp`. That endpoint calls the API inside the
  process, behind the authentication, and would skip the list. Sessions use
  the stdio MCP server as they do now.
- A `milepost` command the agent types has no token in its environment, on
  purpose. On a runner the launch writes the session token to a file of mode
  0600 in the session's plugin directory and sets `MILEPOST_TOKEN_FILE` to it.
  The CLI reads that before `token_command` and the default token file.
- `milepost agent guard` lets a command pass when the server cannot be asked.
  Over a remote link that would switch the merge guard off now and then. The
  launch therefore stores the project's prefix and agent instruction paths
  next to the token, and the guard uses them when the server does not answer.

The token is created when the runner claims `session.launch`, and the database
holds only its hash. It ends with the session, and a new launch replaces it.

Runs on `local` keep the server token, because that path must not change here.

### 8.3 What stays on the runner

The runner reports for each of `claude`, `codex`, `git` and `gh` whether it was
found, its version, and whether it is signed in. It does not send environment
variables, tokens or the content of configuration files. Error output of a tool
is sent, as the server shows it on the task today.

### 8.4 What a runner has to trust

The server can make a runner start an agent, and an agent can run commands. So
whoever controls the server controls every registered runner, with the rights of
the user that runs it. This is why the connection is limited to the tailnet, why
the runner refuses a server URL that is neither `https` nor loopback, and why a
cloud host for the server has to be treated like the owner's own machine.

The other direction is narrower but not empty. An agent on a runner can write
tasks in projects that list its runner. If such a project also lists `local` and
starts Todo tasks automatically, that agent can cause a session on the server's
machine. This is accepted, since the owner put both into one list. Projects that
do not list the runner are out of its reach.

### 8.5 Settled while building the session token

- A host on a runner ends when the server answers 410, on a poll or on an
  upload, or 401 five times in a row. Any other answer starts the count again,
  and an unreachable server does not count. A host on the server's own machine
  keeps its behavior: it still uploads what is left after a 410.
- The host sends the highest event number in its spool when it fetches its start
  parameters. The server numbers its own events after it, so a log the server
  has not seen yet keeps its place.
- The agent's environment also gets `MILEPOST_URL`, because the runner's own
  configuration may name another server.
- The guard uses the stored project facts only for a command in the repository
  of the session's worktree. In any other checkout it has nothing to go by and
  lets the command pass, as before.
- The project list has the paths of the runners in `runner_paths`.

## 9. Runner API

All endpoints are under `/api/v1/runner` and take the runner token, except
`register`, which takes the one-time code.

| Endpoint | Purpose |
| --- | --- |
| `POST /register` | Code for token. |
| `POST /heartbeat` | Instance, version, capabilities, held jobs with claim tokens, live sessions, previews. The reply names jobs that are no longer held and carries the settings the runner needs. |
| `POST /claim` | Long poll, 25 seconds by default and 60 at most, like the host's command poll. Returns jobs up to the free slots given, and canceled job IDs. |
| `POST /jobs/{id}/log` | Append to the run log at an offset. |
| `POST /jobs/{id}/result` | Success, failure, canceled or handed back. |
| `GET /jobs/{id}/images/{image}` | An image the job refers to. |

Each heartbeat carries a protocol number. The server supports its own number and
the one before it, so the server can be updated first. A runner outside that
range shows "Needs update", gets no new jobs, and its running sessions go on. A
runner that is newer than the server shows "Server is older" in the same way.
When to raise the number is in section 6 of the
[web update design](2027-01-01-milepost-web-update-design.md).

The owner side has endpoints to list, add, rename, enable, disable and revoke
runners, to list and cancel jobs, and to set a project's runner list. They need
the server token.

## 10. Starting work with no runner

- **Refine and AI jobs**: the job waits. The task shows it as waiting with the
  runner names, and the timeout counts only from the claim.
- **Start agent by the owner**: the session is created in `starting` and waits.
- **Auto start**: skips a project with no online runner in the same way it skips
  one whose repository is missing. Otherwise it would fill the queue overnight
  and start everything at once in the morning.
- **Auto resume**: a due resume waits for the session's runner. The restart of a
  start that failed on the sign-in goes to the runner the owner chose for it, and
  waits for that one. When it is no longer in the project's list, the restart
  fails and a comment says why, it does not move to another runner. Revoking the
  runner ends the retry with the session. A start without a choice picks from the
  list again.
- **Create repository**: the job waits, and the project's settings say so with
  "Cancel" (section 6.3).
- **Usage limits** belong to the account signed in on a runner, so the stored
  limits get a runner column. The backend switch and auto start look at the
  limit of the runner that would run the work.

With no tools on the server's own machine, `local` is online but fails the tool
check of section 5.2, so it never claims. The Agent and Refine buttons follow
the project's runners, not the server's own `claude`.

## 11. How the owner uses it

**When.** Once per machine, to let it run agents for a milepost server that lives
somewhere else. After that only when a runner is offline or a machine is
replaced. Someone who runs everything on one machine never opens any of this.

**Add a runner.**

1. On the other machine, install milepost (`make install` in a checkout, see
   `deploy/README.md`) and `claude` or `codex`, `git` and `gh`, and sign in to
   them there. The server cannot do this part.
2. Open Preferences (Rail or palette), section "Runners". It lists "This server"
   first. Press "Add runner", enter a name such as `studio`, and press "Create".
3. The dialog shows two commands to run on the other machine, each with a copy
   button, and the one-time code.
4. On that machine run `milepost runner register --url <server URL>` and paste
   the code. Then run `milepost runner run`, or install the service described in
   `deploy/README.md` so it starts with the machine.
5. The row in Preferences changes from "Not connected yet" to "Online" and lists
   the tools it found. If the code expired, "New code" makes another one.

**Choose runners for a project.** Open the project's Settings, section
"Runners". Add a runner, enter the path of the repository's main checkout on that
machine, and press "Add". The machine may be offline. Add more and drag them into order: the first one that is
online is used. The path shows a check mark once the runner has confirmed it, or
the reason it cannot be used. With no runner listed the project runs on the
server's own machine as before. The setting does not clone the repository and
does not move sessions that already exist. "Default runners" in Preferences is
the same list for work that belongs to no repository, such as AI search. It also
decides where a new repository is made.

**Create a project's repository.** Use this for a new project that has no
repository on any machine. For one that is cloned on a runner already, add the
path as above.

1. Once, put the machine that should hold new repositories first in "Default
   runners" (Preferences, "Runners").
2. Open the project's Settings. Under "Local repository path", leave the URL
   empty for a new repository or enter one to clone, and press "Create
   repository".
3. When the machine is online, it appears under "Runners" with its path, and
   "Repository found" follows. That is the finished state, there is no path to
   enter.
4. When it is offline, the line "Waiting for a runner" takes the place of the
   button. Leave the page if you like: the repository is made when the machine is
   back. "Cancel" drops the request.
5. On a failure the reason stays under the button, and nothing else has changed.
   Fix what it names and press the button again.

In an Ask chat the agent does the same with `create_project` once you have
confirmed the name, and says on which runner the repository is or for which one
it waits. A chat that runs on a runner makes the repository on that machine. In
a task session on a runner the agent is refused and tells you so: open the Ask
tab and ask there.

**Daily use.** Refine, Ask and Start agent are pressed as before. When the
project lists several runners, the Start agent dialog has a "Runner" field set
to the first online one, and choosing another pins the session to it. The Agent
tab shows the runner's name above the message box, left of the usage. While something waits, it
says so in place: "Waiting for a runner. studio is offline since 14:02." with a
"Cancel" button. Nothing has to be pressed when the runner comes back.

**See and cancel what waits.** Preferences, "Runners" shows under each runner
what is running there and, below the list, what is waiting and for which
runner. Each line links to its task and has "Cancel". Canceling a Refine run
leaves the task as it was. Canceling a start that waits removes the session and
gives the task its earlier status back. Canceling a running agent session is not offered
here, the line links to the Agent tab where Finish is.

**A runner is offline.** Its row says since when. Tasks stay fully usable.
Sessions on it keep their log and show "Runner offline". An agent that still
reaches the server goes on and takes messages at once. Otherwise messages wait:
wake the machine to go on. If it will not come back, finish the session in the
Agent tab and start a new one, which uses the next runner. Commits that were not
pushed stay on the old machine, and the confirmation says so.

**Remove a runner.** "Disable" stops new work and keeps the registration.
"Revoke" asks for a confirmation that names the runner and its live sessions,
then ends its access. It does not delete files on that machine. An agent that is
working there is told on its next contact with the server and stops then. If the
machine is offline, that is when it comes back.

**When done.** There is nothing to close. A runner that shows "Online" and a
project path with a check mark are the finished state.

The same can be done with `milepost runner list`, `milepost runner add`,
`milepost runner revoke` and `milepost project update --runner name=path`.

**Default runners from the command line.** Use this once, when AI search, Inbox
sort and the other work without a repository should also leave the server's own
machine. `milepost runner default` prints the list. `milepost runner default
studio local` sets it, first choice first. `milepost runner default --clear`
empties it, and the work runs on the server directly again. It changes nothing
for projects: each has its own list. Work that is already waiting follows the new
list. After `--clear` it goes to the server's own machine, and ends with the
reason when that machine does not have the tool.

**What waits, from the command line.** `milepost runner jobs` lists what waits or
runs and on which runner (`--all` adds what has ended). `milepost runner cancel
<job ID>` cancels one. For a Refine run, Stop on the task does the same. Nothing
has to be done when a runner comes back: it takes what waits for it.

### 11.1 Settled while building the web UI

The owner chose these from screenshots of a first version:

- A runner's row in Preferences always shows its four tools. A missing tool or
  sign-in is visible without opening anything.
- What waits is one list below all runners, because a job can wait for any of
  several.
- The Agent tab names the runner above the message box, left of the usage. In
  the toolbar the name pushed Finish to a second line on a phone. Only a session
  on another machine shows a name.

Building it settled these:

- A runner on another machine is saved together with its path, so the project
  setting asks for the path before it adds the runner. "This server" uses the
  project's repository path and is added at once.
- The "Runner" field sends nothing until the owner chooses. The server then
  picks the first online runner when the start runs, not when the dialog opened.
- A waiting Refine keeps "Waiting..." on its button, and the reason with
  "Cancel" is a line under the task's header.
- Messages that an agent on an offline runner has not taken are listed above
  the message box, each with "Withdraw". A message leaves the box as soon as it
  is listed, even while its send is still unanswered. When the send then fails,
  its text and images come back to the box.
- "Default runners" shows only when a runner on another machine is registered.

## 12. Testing

- **Store**: claim eligibility for each point of section 5.2, order with
  several runners, fallback at the offline limit, lease expiry for both sorts of
  kinds, claim limit, stale token, cancel in each state, the startup grace, and
  enqueueing an existing key.
- **Model**: a TLA+ model of claim, renew, expire, report, cancel and restart,
  next to the existing one in `docs/tla/`, with "at most one accepted result" and
  "a waiting repeatable job is eventually claimed while an eligible runner stays online".
- **Authentication**: a table over every registered route that asserts which of
  the three tokens opens it, so a new route fails the test until it is listed.
  Every MCP tool, the hook and the guard run once under a session token. A host
  whose token ended exits, and so does one whose runner was revoked.
- **Runner process**: against a real server in a test with a stub CLI. Kill the
  server in the middle of a job, kill the runner, delay the network past the
  lease, and send the same result twice.
- **Compatibility**: the existing Refine and agent tests pass unchanged with an
  empty runner list. A test asserts that this path writes no `runner_jobs` row.
- **PID safety**: a test fails when the server's kill function is called for a
  session whose runner is not `local`.
- **End to end**: a server without tools on its `PATH` and one stub runner. Start
  a session, answer it, stop the runner, see the waiting state, start the runner
  again, finish.

## 13. Delivery

Each slice is one pull request or a short series, and leaves `main` usable.

1. This document and the older documents it contradicts.
2. Interfaces for AI runs, repository and GitHub operations and session hosts,
   with the Local Runner behind them. No change in behavior, no migration.
3. Tables, queue, leases, runner tokens, the runner API, `milepost runner
   register` and `run`, and the CLI commands to manage runners and a project's
   list. The only operations are `repo.check` and `probe.*`.
4. Refine and the other AI jobs through the queue.
5. Agent sessions and Ask: worktrees, hosts, session tokens, images, merge, pull
   request watch, auto-merge, cleanup and disk.
6. Web UI: Runners in Preferences, the project setting, the waiting and offline
   states, the preview link.
7. A check with the server and the runner on different hosts, the launchd agent
   of a runner (`make install-runner-plist`), and the final state of
   `deploy/README.md`, `docs/web-ui.md`, `SECURITY.md`,
   `README.md` and `AGENTS.md`. The last one describes where milepost runs and is
   read by agents, so its pull request needs the owner's confirmation to merge.

Slices 4 and 5 both need slice 3 and do not depend on each other. Slice 6 needs
both.
