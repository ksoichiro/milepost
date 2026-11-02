# Agent restart implementation plan

Spec: `docs/superpowers/specs/2026-11-03-fuda-agent-restart-design.md`. Work
the tasks in order, test first, one commit per task. Run `make ci` before the
last task is called done.

Helpers the tests reuse (read them before writing a test):

- `internal/agent/manager_test.go` (package `agent_test`): `newStartEnv`,
  `hostSpawner` (a stub claude behind `host.Run`; its `HostProcess` has a nil
  `Done`), `startTask`.
- `internal/agent/chat_test.go`: chat sessions over the same helpers.
- `internal/server/api_agent_test.go` (package `server_test`): `newAgentAPI`,
  `newAgentAPIQueue`, `e.do`, `agentToken`.

## Task 1: Manager.Restart

Files: `internal/agent/manager.go`, `internal/agent/manager_test.go`.

- [x] Tests (see them fail):
  - Restart of an `idle` task session: the old host receives `stop`, exactly
    one new host is spawned, and the new `host/start` event carries `--resume`.
  - `running` and `requires_action` give `store.ErrConflict` and spawn nothing.
  - A session whose host is gone (`stopped`) gives `store.ErrConflict`.
  - `stopAndWait` reporting that the host may still run gives an error and
    spawns nothing (use a spawner whose `Done` never closes and a short
    `StopGrace`).
  - Two concurrent `Restart` calls spawn one host.
  - A `Send` during a restart waits and its message reaches the new host.
  - A pending `resume_at` is cleared.
  - The same restart works for a chat session.
- [x] Split `resume`: the lock loop stays in `resume`, the rest (from the "Whatever
  happens next" line to the end) becomes `resumeLocked(ctx, a)`. Keep the
  early return for "not gone" inside `resume` only, so `Restart` does not hit it.
  All existing resume/Send tests must still pass.
- [x] Add `Restart(ctx, sessionID)` as in spec 3.1: read, require `idle` and a
  live host, take the `resuming` lock (same loop as `resume`, extract it into a
  small helper both use), `stopAndWait`, `waitHostGone` (with a nil wake
  channel), `ClearAgentResume`, re-read the session, `resumeLocked`.
- [x] Commit: `feat(agent): restart an idle session's host`.

## Task 2: Restart after the turn

Files: `internal/agent/manager.go`, `internal/agent/manager_test.go`.

- [x] Tests:
  - `RestartAfterTurn` on a `running` session does nothing until the stub
    claude ends its turn, then the session restarts once.
  - On an `idle` session it restarts at once.
  - A session that ends `failed` or `stopped` before going idle drops the entry
    and is not restarted later.
  - Asking twice restarts once.
- [x] Add a `restartAfter map[string]struct{}` guarded by `m.mu`, initialized in
  `NewManager`. `RestartAfterTurn` adds the ID (restarting at once when `idle`)
  and returns `store.ErrNotFound` for an unknown session.
- [x] In `AppendEvents`, after `Notify`, call `m.runPendingRestart(sessionID)`:
  if the ID is in the set, read the session, delete the entry when the state is
  `idle` (then `go Restart` with a background context and log failures with
  `slog.Warn`) or `stopped`, `failed`, `finished` (no restart), else leave it.
- [x] Commit: `feat(agent): restart a session when its turn ends`.

## Task 3: API route

Files: `internal/server/api_agent.go`, `internal/server/api_agent_test.go`,
`web/openapi.json`, `web/src/api/schema.d.ts`.

- [ ] Tests: `POST /api/v1/agent-sessions/{sid}/restart` returns 204 for an
  idle session, 409 for a running one, 404 for an unknown ID, 503 when the host
  cannot be reached, and requires the token. With `{"after_turn": true}` a
  running session is accepted with 204.
- [ ] Register `restart-agent-session` next to Interrupt with an input holding
  `SID` and a body `{after_turn bool}`, `Errors: 409, 503`, using `agentGate`
  and `mapAgentErr`. Nothing chat-specific.
- [ ] Run `make openapi` and commit the two generated files.
- [ ] Commit: `feat(server): add the agent session restart route`.

## Task 4: Client and MCP tool

Files: `internal/client`, `internal/mcp/tools.go`, `internal/mcp` tests,
`plugins/fuda` usage text.

- [ ] Tests: the client calls the route with `after_turn`; the stdio server
  lists `restart_agent_session` and the HTTP server does not; without
  `FUDA_AGENT_ID` the tool returns an error naming the cause; with it, the tool
  calls the route for that ID with `after_turn` true.
- [ ] Add a client method for the route. Add the tool through the existing `add`
  helper, registered only where `WithLocalPRContext` applies (read how `local`
  is passed in `registerTools`).
- [ ] Add one sentence to the plugin's MCP instructions and skill: after
  changing MCP settings or `CLAUDE.md`, call the tool and end the turn.
- [ ] Commit: `feat(mcp): let an agent restart its own session`.

## Task 5: Web button

Files: `web/src/api/mutations.ts`, `web/src/features/agent/ActivityBar.tsx`
(or the toolbar component that hosts the Interrupt and Merge buttons),
their tests.

- [ ] Tests: the button shows for a task session and a chat, is disabled unless
  the state is `idle` or the agent is unavailable, and posts to the route with
  `after_turn` false.
- [ ] Add `useRestartAgent(sessionId)` modeled on `useInterruptAgent`, with a
  hint text under the button. Check the existing component for where idle
  controls go (spec 3.5).
- [ ] `make web-e2e` stays green; add a flow only if an existing agent flow
  makes it cheap.
- [ ] Commit: `feat(web): add a Restart button to the Agent tab`.

## Task 6: Docs and wrap-up

- [ ] Add the restart entry to the status list in `AGENTS.md` (spec and plan
  paths, one sentence).
- [ ] `make ci`; quote the result in the final report.
- [ ] Run `make preview TASK=<task ID>` and give the URL for the owner to try
  (button on an idle session, then check that the timeline shows "Agent
  exited" and "Agent resumed").
- [ ] Commit: `docs: record the agent restart`.
