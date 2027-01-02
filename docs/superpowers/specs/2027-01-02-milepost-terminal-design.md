# milepost: a terminal in the web UI

Status: built. The owner chose an interactive terminal, and, from screenshots,
a panel opened from a task or a project (section 3.1) over a separate terminal
page.

## 1. Intent

The owner sometimes wants to run a command or look at a file in a session's
worktree or in a project's repository. Today that takes another terminal app,
and ssh when the directory is on another machine. This adds a terminal to
the web UI that works for both places, on the server's own machine and on
runners, at desktop and phone width.

Out of scope: several panes side by side, recording, sharing a terminal with
another person, and giving the output to the agent.

### 1.1 `!` or the terminal

The message box of the Agent tab already runs a command with `!`
(`2026-11-19-fuda-message-box-commands-design.md`). Both stay, because they
answer different needs.

| | `!` in the message box | Terminal |
|---|---|---|
| For | giving a result to the agent | looking at something yourself |
| Output goes to | the session log and the agent | your browser only |
| Secrets in the output | no, the agent would read them | acceptable |
| Programs that ask or redraw (`less`, `vim`, a login) | no | yes |
| Limit | 2 minutes, 64 KiB | none |
| Needs an agent session | a running one | none |

## 2. What is decided

- **Interactive terminal**, not a list of one-off commands (owner).
- **Reconnect.** Closing the browser leaves the shell running. Opening the
  panel again shows the last 256 KiB of output and goes on. This was wished
  for if it was not too hard, and the design gives it.
- **The server token is required.** Without one the button is not shown and
  the API answers 403. Unlike agent sessions there is no exception for a stub.
- **Nothing that is typed or printed is stored**: not in the database, not in a
  file, not in a log, not in the service worker's cache. The database has one row
  per terminal with its place and times.

## 3. How the owner uses it

When: to check a file, a log or the state of a worktree, to run a command whose
output should not go to the agent, or to answer a program that asks something.

### 3.1 Opening it

- **In a task**: open the task, go to the Agent tab and press **Terminal** in the
  toolbar. The shell starts in the session's worktree, on the machine the
  session is on. The button is there while the worktree exists, whether or not
  the agent is running.
- **In a project**: press the terminal icon next to the project's name in the
  Rail, or choose **Terminal** in the project menu on a phone. The shell starts
  in the project's repository, on the machine the project uses for its
  repository: the first runner of its list that is connected, or the server's.
- **From the palette**: "Open terminal" opens the one of the current project.

If a terminal is already open for that place, the button shows it again and does
not start another one. **New** in the panel starts one more.

The panel lies at the bottom of the window on a desktop and covers the screen on
a phone. It stays while the owner moves between pages.

### 3.2 Using it

1. Type. The shell is the login shell of that machine's user, with the PATH it
   has in a terminal app. It also reads the same startup files. One that always
   goes into tmux would show that tmux session and not this directory, so leave
   it out there when `$TERM_PROGRAM` is `milepost`.
2. The header says which machine and directory this is. With more than one
   terminal open there is a tab for each.
3. On a phone a row of keys above the keyboard has Esc, Tab, Ctrl, the arrows,
   and Ctrl-C. Ctrl applies to the next key.
   A finger that moves over the output scrolls it. A program that fills the
   screen gets arrow keys instead.
4. **Hide** (or the same button again) puts the panel away. The shell and what
   runs in it go on.
5. **End** stops the shell and everything started in it that did not detach
   itself. So does typing `exit`.

It does not tell the agent anything and does not change the session or the task.
The agent and the terminal share the worktree, so a file changed in one is
changed in the other.

### 3.3 When it ends

- On `exit` or **End**.
- When the session's worktree is removed (finish, discard, clean up). The
  terminal is ended first, so nothing holds the directory.
- After 24 hours in which no browser had it open.
- When the runner is revoked, or its machine restarts.

The panel then says why it ended and offers **New**.

### 3.4 When it does not work

- The runner is offline, too old or has no permission for the project: the
  panel shows the reason in place of the shell, with **Try again**.
- The runner's machine went to sleep while a terminal was open: the panel says
  that the machine does not answer. The shell goes on when the machine is back.
- The browser lost the connection: "Reconnecting". What was typed in that time is
  not sent.
- 10 terminals are open: the panel says so. End one first.

## 4. How it works

```mermaid
sequenceDiagram
  participant B as Browser
  participant S as Server
  participant R as Runner
  participant H as Terminal host
  B->>S: POST /terminals (place)
  alt on a runner
    R->>S: claim terminal.open (with a token)
    R->>H: start, detached
  else on the server's machine
    S->>H: start, detached
  end
  loop while open
    H->>S: poll (long poll) for keys and sizes
    H->>S: output from offset N
    S-->>B: stream (SSE)
    B->>S: keys, size
  end
```

### 4.1 Terminal host

`milepost terminal host` is a hidden command, one process per terminal. It is
started in a session of its own (`Setsid`), because launchd kills the process
group of a service that stops. So a terminal survives a deploy of the server and
a restart of the runner.

It starts the login shell on a PTY, in the directory it was given, with the login
shell's environment and without `MILEPOST_*`, `CLAUDECODE` and the other marks of
a hosting agent. `TERM_PROGRAM=milepost` lets a startup file tell this terminal
from others. It keeps the last 256 KiB of output in memory with the offset
of the first byte. When it cannot reach the server for 30 minutes, or the server
answers 410, it hangs up the shell's process group and exits. That is how it
ends too when the server is gone for good.

### 4.2 Transport

The host always connects out, like every other part of a runner (section 3 of
the runner design). Nothing on the runner listens.

- **Keys and sizes**: the host long-polls. Events carry a number, and the
  server keeps them until the next poll acknowledges them. The number starts
  again with each server process, which the host sees from an `epoch`.
- **Output**: the host posts bytes with their offset. The answer is the offset
  the server wants next. A server that has restarted wants 0, and the host sends
  what it still has. The server keeps the same 256 KiB in memory.
- **Browser**: reads the output as server-sent events through `fetch`, with the
  offset as the event ID, and posts keys in order. A gap in the offsets clears the
  screen before going on. Output from before the connection is marked `old`. The
  browser draws it, but does not answer what a program asked the terminal in it,
  because that answer would reach the shell as if it was typed.

| Option | Why not, or why |
|---|---|
| WebSocket in the browser | A browser cannot set the `Authorization` header on it, so the token would go into the URL or a cookie. It is also a second transport next to the agent stream. |
| SSE and POST (chosen) | Same code path, authentication and proxies as the agent stream. A key costs one small request. |
| ssh from the server to the runner | Needs an open port on the runner and keys on the server. |
| A job per command in the runner queue | No interaction, and the command and its output would be stored in the database. |

PTY: `github.com/creack/pty`, small and without cgo. Screen: `@xterm/xterm` with
its fit addon, the library that VS Code uses. It is loaded when the panel is
first opened, because the entry bundle has a limit.

### 4.3 On a runner

A new job kind `terminal.open` carries the ID and the directory, and the runner
protocol becomes 5. An older runner does not get the job, and the panel says
that the runner has to be updated.

Section 6 of the runner design says that no kind runs a command given by
the server as text. The job still has none. What the owner types does reach the
shell through the server, over the terminal's own connection. That section now
names this as the one exception, with what limits it: only the server token opens
a terminal and only for a directory of a session or project that the runner is
listed for.

### 4.4 Tokens

Each terminal has a token (`mptt_`), made when it is started. Only its hash is
stored. It opens the three endpoints of the host and nothing else, and no other
token opens those.

| Token | Open and use a terminal | Host endpoints |
|---|---|---|
| server token | yes | no |
| session token of an agent on a runner | no | no |
| runner token | no | no |
| terminal token | no | its own terminal |

Ending a terminal ends its token, which the host learns from the 410.

### 4.5 API

Owner:

- `GET /api/v1/terminals`: the open ones, and whether terminals are available.
- `POST /api/v1/terminals` with `session_id` or `project` (its prefix), `cols`, `rows`.
- `GET /api/v1/terminals/{id}/stream?offset=`
- `POST /api/v1/terminals/{id}/input` with base64 `data`, or `cols` and `rows`.
- `DELETE /api/v1/terminals/{id}`

Host, under `/api/v1/terminal-host/`: `poll`, `output`, `exit`.

### 4.6 Life cycle

A row in `terminals` is `starting`, `running` or `ended`. Every minute the
server ends terminals nobody has had open for 24 hours, those on its own machine
whose host has been silent for 2 minutes, and those on a runner whose host has
been silent for 24 hours. Ended rows are deleted after 7 days.

Before a worktree is removed, the server asks its terminals to hang up and waits
up to 3 seconds.

## 5. Security

The server token could already start an agent that runs any command. With the
terminal it does so directly. `SECURITY.md` says this. Requests are logged with
their method and path only, never with a body.

## 6. Tests

- Store: token only as a hash, ended on close, revoke and removal, cap of 10.
- Server: no server token gives 403. Each other token is refused on each route.
- Hub: offsets, gaps, restart (`epoch`), order of keys.
- Host: a real PTY with `/bin/sh`: echo, size, exit code, hang-up of children,
  environment.
- Runner: `terminal.open` starts one host per ID. An older protocol gets the
  reason.
- Web: panel states, hidden without a token, phone keys.
- End to end: open, type, reload, see the output again, end it. On a desktop, a
  phone and a runner.
