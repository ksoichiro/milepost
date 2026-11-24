# Agent restart

Design for restarting the claude process of an agent session so that settings
read only at startup are read again. It extends "Start, continue, start fresh,
interrupt, stop" in agent sessions (`2026-10-31-fuda-agent-sessions-design.md`,
section 4.7). Where the two differ, this document wins.

## 1. Intent

claude reads user, project and local settings, plugins, MCP servers, hooks and
`CLAUDE.md` only when its process starts. A long session therefore keeps the
configuration it started with. In a terminal the owner quits and runs
`claude --continue`. In fuda the host stops only on the idle timeout (12 hours
by default), finish, or task deletion, so there is no way to do the same.

Goals:

- Restart the claude process of a session, keeping the conversation, so the
  new process reads the current configuration.
- Let the owner do it from the Agent tab, and let the agent ask for it through
  an MCP tool.
- Work for task sessions and project chats alike.

Non-goals:

- A general Stop button. After a restart the session is running again.
- Restarting while a turn is in progress (see section 2).
- Changing the model, effort or permission mode on restart. The new process
  uses the arguments the host builds today (`--resume`, 4.4 of the sessions
  design).

## 2. Decisions

These were settled by the owner on the task.

- Entry points: a "Restart" button in the Agent tab and an MCP tool the
  agent calls on its own session. Amended: task sessions no longer get the
  tool (see 3.4). The owner decides when instructions are reloaded, because
  an agent that changes its own CLAUDE.md, hooks or plugin and reloads them at
  once escapes review, and auto-run sessions make that a real path.
- Chats are included. They share the session routes, so no extra route.
- The new host starts at once. The session does not wait for the next message.
- Only an `idle` session restarts. The button is disabled otherwise and the API
  answers 409.
- The MCP tool is called inside a turn, so the session is `running`. It
  therefore only schedules the restart, and the restart runs when the session
  becomes `idle`.

## 3. Design

### 3.1 Manager

`Manager.Restart(ctx, sessionID)`:

1. Read the session. Not `idle` is `store.ErrConflict`. A session whose host is
   already gone needs no restart: return `ErrConflict` too, since the next
   message resumes it anyway.
2. Take the in-flight lock the resume uses (`resuming`) and keep it from the
   stop until the new host is spawned, so a concurrent `Send` or `Restart`
   waits instead of starting a second host. `resume` takes that lock itself
   and returns early when the host does not count as gone, so its body moves
   into a `resumeLocked` that expects the caller to hold the lock. `resume`
   becomes lock plus `resumeLocked`, and behaves as before.
3. Stop the host with `stopAndWait`, which `finish` already uses. If it
   reports that the host may still run, return an error and do not spawn
   another one. A late `host/exit` after the new `host/start` would otherwise
   mark the new run `failed`. A process that has exited does not yet mean the
   stored state is `stopped` (the host's `host/exit` event may still be on its
   way), so also wait with `waitHostGone` until the session counts as gone,
   and fail if it does not.
4. Clear a pending `resume_at` (as Interrupt does), then call `resumeLocked`.
   The session goes `idle`, `stopped`, `starting`, then `idle` when the new
   host reports its start. A later owner message moves it to `running`.
   `Restart` returns once the host is spawned and does not wait for
   `system/init`, like `Send`.

Nothing is added to the timeline: the host records `host/exit` and then
`host/start` with `--resume`, which the tab already shows as "Agent exited" and
"Agent resumed" (`web/src/features/agent/timeline.ts`).

### 3.2 Scheduled restart

`Manager.RestartAfterTurn(ctx, sessionID)` records the session ID in an
in-memory set and returns. `AppendEvents` already runs after the host's events
are stored (the state is derived from them), so it checks the set there: when
the session is `idle`, it removes the ID and calls `Restart` in a goroutine
that is not tied to the host's request. If the session is already `idle` when
asked, it restarts at once. Any other state is accepted: `running` and
`requires_action` end in `idle` when the turn ends.

The set is not stored. A server restart drops it, and the agent or owner asks
again. This is accepted because hosts are detached from the server and a
restart request is cheap to repeat. A session that ends in `failed`, `stopped`
or `finished` instead of `idle` drops its entry.

### 3.3 API

`POST /api/v1/agent-sessions/{sid}/restart`, body `{"after_turn": bool}`,
`204 No Content`, same gate and error mapping as Interrupt (`agentGate`,
`mapAgentErr`).

- `after_turn` false (the button): `Manager.Restart`. 409 when not `idle`.
- `after_turn` true (the MCP tool): `Manager.RestartAfterTurn`.

The OpenAPI file and the generated web schema are regenerated with
`make openapi`.

### 3.4 MCP tool

`restart_agent_session`, registered only on the stdio server, like
`WithLocalPRContext`, because the HTTP endpoint has no session environment. It
reads `FUDA_AGENT_ID` (set by the host in claude's environment) and calls the
route with `after_turn` true. Without that variable it returns an error that
says it can only run inside a fuda agent session.

The description tells the agent that the restart happens after the current
turn, that the conversation continues, and that it should end its turn
promptly. Plugin usage text (`plugins/fuda`, MCP instructions) mentions the
tool once, for the case of changed MCP or CLAUDE.md files.

Amendment: the tool exists on the server, but a task session cannot call it.
Claude gets it in `--disallowedTools` (both server names) and Codex gets an
`enabled_tools` list without it (`host.TaskFudaTools`), the same exclusion
chats already had through `ChatFudaTools`. The plugin skill tells the agent to
ask the owner to press Restart. The error above therefore only shows for a
session that is not from fuda. The host also writes `FUDA_AGENT_ID` into the
wrapper script (next to `FUDA_URL` and `FUDA_TOKEN`) so the stdio server does
not depend on the agent process passing its environment on.

### 3.5 Web

A "Restart" button in the activity bar above the input box, next to where
Interrupt sits while the agent works. It is shown for task sessions and chats,
only while the session is `idle` and the agent is available, so it never
appears when it would be refused. It calls the route with `after_turn` false
through a `useRestartAgent` mutation that invalidates what `useInterruptAgent`
does. Its tooltip says the conversation is kept and settings are read again.

## 4. Tests

- Manager: restart of an idle session spawns one host and the stub claude is
  started with `--resume`; `running` is `ErrConflict`; a host that does not stop
  spawns nothing; two concurrent restarts spawn one host; a pending `resume_at`
  is cleared; the same for a chat.
- Scheduled restart: a `running` session restarts once it goes idle; a session
  that fails first drops the entry.
- API: 204, 409, 404, 503 and the token requirement; `after_turn` true accepts a
  `running` session.
- MCP: the tool is absent from the HTTP server, errors without
  `FUDA_AGENT_ID`, calls the route with it.
- Web: the button shows only while `idle` and calls the route.
- Update the "Stop" paragraph of the sessions design (4.7) to point here.
