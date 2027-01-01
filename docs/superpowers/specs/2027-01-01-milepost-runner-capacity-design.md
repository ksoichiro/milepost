# Session limit and load of a runner

Extends the [Remote Runner design](2026-12-27-milepost-remote-runner-design.md)
(5.2, 5.6).

## 1. Goal

`max_working` limits the sessions of all machines together. Each machine can take
a different number of agents, so the owner sets a limit per runner, and sees how
busy a machine is where the limit is set.

Not part of this: choosing a machine by its load, and starting a machine when it
is needed. The order of a project's runner list still decides (5.2).

## 2. How the owner uses it

**When.** A machine gets slow or runs out of memory because too many agents work
on it, or a small machine is added next to a large one.

**Where.** Preferences, "Runners". Every row, also "This server", shows the CPU
and memory in use, each with a bar, and how many sessions are working. It is
updated while the screen is open. The number of working sessions is highlighted
at the limit. The bars keep one color, because a high load stops nothing. A
machine that reports no load has no bars.

**Set the limit.** Enter a number in "At most ... at once" of the
row and leave the field or press Enter. It is saved at once and applies to the
next start. Sessions that work already go on. Empty the field to remove the
limit, which is how every runner begins.

**What happens at the limit.**

| Start | On a full runner |
| --- | --- |
| Auto start, also of a task released by its prerequisite | waits until a session there stops working. It does not go to the next runner of the list. Tasks for other runners start meanwhile |
| Auto resume | waits, without holding up the resumes on other runners. The Agent tab says what it waits for |
| A session started again after a failed sign-in | like auto resume |
| Start agent | the dialog warns, and the start needs a confirmation |
| Start agents | starts as many tasks as the chosen runner has room for, and strikes out the others |
| A message to an agent that waits or is idle | is delivered as always |

High CPU or memory stops nothing. It is shown so that the owner can choose the
limit.

**When done.** Nothing. The limit stays until it is changed.

## 3. Decisions

### 3.1 What counts

The task sessions in `starting` or `running`, which is what `max_working` counts.
Ask does not count, and a session that waits for the owner gives its slot back.
Both limits apply: an automatic start needs room in each.

A start on a Remote Runner belongs to no runner until one has made its worktree.
It is counted on the runner it is expected on, which the session keeps as
`planned_runner_id`. Without that, two starts in a row would both see a free slot.

### 3.2 Who keeps to the limit

Only automatic starts do. The owner may go over it. Auto start and auto resume
look at the limit before they choose, and the store looks again in the transaction
that creates the session or takes the resume, because the owner can start one in
between. The store answers `ErrRunnerFull`, or `ResumeFull` for a resume, and
changes nothing. The task is not marked as tried and keeps its release.

Whether a start is automatic is a field of its own (`WithinRunnerLimit`). The
trigger does not tell: a restart after a failed sign-in keeps the trigger of the
start it repeats.

Auto start leaves slots for due resumes, on the runner as in `max_working`. A
resume whose runner is full takes no slot of `max_working`, as it could not use
it.

Two cases are accepted:

- A waiting start whose expected runner goes offline is taken by the next one in
  the list, even when that one is full.
- A start by the owner in the moment between taking a resume and its message can
  end one over the limit.

### 3.3 The limit is the server's

It is a column of `runners` and set with `PATCH /api/v1/runners/{name}`
(`max_sessions`, 0 for none, at most 100). `runner.toml` has no key for it: the
server starts the sessions, and `local` has no such file.

### 3.4 CPU and memory

A heartbeat carries `load`: the CPU in percent of all cores, and the used and
total memory in bytes. A value that cannot be read is left out, and nothing else
of the runner depends on it. The server keeps the last one and shows it while the
runner is online.

- Linux: `/proc/stat` read twice, `/proc/meminfo` with total minus
  `MemAvailable`.
- macOS: `iostat` over one second, and `vm_stat` with `hw.memsize`. Used is
  anonymous (without purgeable), wired and compressed memory, which is what
  Activity Monitor calls "Memory Used".
- Elsewhere nothing is reported.

The reading takes a second, so it runs next to the heartbeats and each one sends
the latest result.

### 3.5 Old and new versions together

The heartbeat's schema refuses unknown fields, so a new runner would lose its
connection to an older server. The reply has `accepts_load`. A runner sends `load`
only after a reply said so, and stops when a heartbeat fails, so a server that was
rolled back is reached again. The protocol number stays.

## 4. API

- `Runner`: `max_sessions`, `working_sessions`, `load` (`cpu_percent`,
  `memory_used`, `memory_total`).
- `UpdateRunnerInput`: `max_sessions`.
- `RunnerHeartbeat.load`, `RunnerHeartbeatReply.accepts_load`.
