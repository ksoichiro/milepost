# fuda Codex backend

Status: slice 1 decided 2026-11-04. Extends the "other AI backends" note in
`2026-10-25-fuda-refine-design.md` and the "other agents" stage in
`2026-10-31-fuda-agent-sessions-design.md`.

## Intent

fuda assumed Claude Code everywhere. An owner with only a Codex subscription,
or one who wants both, should be able to run every place fuda starts an AI CLI
with Codex. The work is large and spans separate protocols, so it is cut into
slices, each shippable alone.

## Decisions (from the task discussion)

- The backend is chosen per start (Start agent dialog, a Refine run), not per
  server or project. Claude Code stays the default.
- Codex is used with the ChatGPT sign-in (the subscription), never an API key,
  because the agent-sessions design says nothing is billed outside the
  subscription.
- Codex models and the Refine check model follow the Claude Code logic: the
  owner-set value wins, then config, then a built-in default.
- Effort and permission modes get Codex equivalents instead of being hidden.
  The usage meters and auto resume show Codex data where Codex offers it.

## Slices

1. **Refine runner (this slice).** A `CodexRunner` next to `ClaudeRunner`,
   chosen server-wide with `refine.backend` / `FUDA_REFINE_BACKEND`.
2. Per-run backend choice for Refine, in the API and the web UI.
3. Agent host and stream parser for `codex exec --json`, stored session id
   (`claude_session_id` is Claude specific), Ask's write-tool ban.
4. Start agent dialog: backend, models, effort and permission equivalents.
5. Codex usage meter, auto resume and Web Push on a Codex limit.
6. Docs rewrite and the plugin packaging for Codex.

Slice 4 decisions:

- The dialog and Preferences get a Backend select (Claude Code default). The
  default backend also comes from `[agent] backend` / `FUDA_AGENT_BACKEND`.
- Model, Effort and Mode are stored per backend: Claude's keep their keys,
  Codex's are `agent_codex_model`, `agent_codex_effort`, `agent_codex_mode`
  (`[agent] codex_*`, `FUDA_AGENT_CODEX_*`). Each follows the agent defaults
  rule (stored, then config, then Codex's own default).
- The lists are fixed in code like Claude's (`internal/model/agentdefaults.go`
  and `web/src/features/agent/choices.ts`), from the visible entries of
  `codex debug models`. The effort list is the union over models.
- Codex modes replace Claude's four: `workspace-write` (default) and
  `read-only` are `-s <mode>` with approvals asked in the Agent tab,
  `auto-review` adds `--approve-for-me`, `full-access` is
  `danger-full-access` with approvals off. Passing them to `codex exec` is
  slice 3.
- `POST .../agent-sessions` takes `backend`. Until slice 3 lands, a valid
  Codex start is refused with 422 before any worktree exists.

Slice 3 decisions:

- The host runs `codex app-server` (JSON-RPC over stdio), not `codex exec`:
  only the app-server can ask for approvals and interrupt a turn, and one
  process serves every turn of a session. `internal/agent/codex` wraps it so
  it reads and prints Claude stream-json lines; the host, the store and the
  web UI keep one event format, and Codex events are stored with source
  `claude`.
- Approvals for commands and file changes appear as `can_use_tool` cards in the
  Agent tab. Allow is `accept`, anything else `decline`. Requests fuda cannot
  show are declined so Codex never waits. Stop interrupts the running turn.
- The conversation ID column stays `claude_session_id` and holds the thread ID
  for Codex. A new `backend` column says which CLI runs the session. The
  thread ID is only known after `thread/start`, so the first `system/init`
  event fills it in and a later one never replaces it. Renaming the column is
  a separate task.
- The app-server runs with `-c sandbox_workspace_write.network_access=true`,
  so the `workspace-write` and `auto-review` modes reach the network like a
  Claude session does. Without it pnpm cannot fetch the registry signature of
  the pnpm release pinned in `packageManager` and refuses to run. Writes stay
  confined to the worktree, plus pnpm's store: the host sets
  `pnpm_config_store_dir` (PNPM_HOME or the per-OS default, plus `/store`,
  unless the owner set one) and adds that directory to
  `sandbox_workspace_write.writable_roots`. Otherwise pnpm, unable to link into
  its home directory, makes a `.pnpm-store` in the worktree and downloads
  every package again. The Go build cache and module cache (`GOCACHE`,
  `GOMODCACHE`, else the go command's per-OS defaults) are in the same
  `writable_roots` list, so `make ci` can build and test. Codex runs every command as `$SHELL -lc '<script>'`
  and the Agent tab shows that string as is; the host already passes the
  owner's login shell environment, so no PATH is added.
- In `auto-review` mode Codex's own reviewer decides inside Codex and no
  approval request reaches fuda. The wrapper turns the
  `item/autoApprovalReview/completed` notification into a text event in the
  timeline: the verdict, the risk level, the command (from the target item) and
  the reviewer's rationale, so a denial leaves a trace. Codex marks the payload
  unstable, so every field is optional, unknown fields are ignored, and a
  payload with neither a status nor a rationale shows nothing. The `started`
  notification is ignored.
- Ask runs Codex in a read-only sandbox with approvals off. Codex sessions use
  the actor `codex`, load no fuda plugin (the MCP server and the Bash guard
  are registered with `-c`, and the skill and project context travel in
  `DeveloperInstructions`, see the plugin injection design section 7), and
  never see OpenAI API keys. `FUDA_AGENT_CODEX` carries the codex argv to the host like
  `FUDA_AGENT_CLAUDE`; the path is `refine.codex_path`.
- Auto start has a backend setting, with Model, Effort and Mode validated
  against it.

Slices 2 to 6 are fuda tasks, not part of this document's code.

## Slice 1

`codex exec` is run like `claude -p`: prompt on stdin, in the repository as the
working directory, no session kept.

```
codex exec --ephemeral --skip-git-repo-check --ignore-user-config --ignore-rules \
  -s read-only --json -C <dir> [--output-schema <file>] -o <file> [-m <model>] -
```

- The reply is read from the `-o` file, not from the event stream. The schema
  and the file live in a temporary directory outside the repository.
- `--ignore-user-config` keeps the owner's `config.toml` (MCP servers,
  profiles) out. Auth still comes from `CODEX_HOME`.
- The read-only sandbox forbids writes, but unlike `claude --restricted` it
  does not confine reads to the working directory. This is accepted for now.
- OpenAI structured outputs need strict schemas, so every property is required
  and objects forbid extras. The objection is therefore required and nullable.
- Failures come from the `turn.failed` event (`error.message`) on stdout:
  401 or "unauthorized" is the sign-in error, "model ... not supported" an
  unknown model, "limit" a usage limit, anything else an API error. These
  patterns come from the recorded samples in `internal/refine/testdata`.
- The blank-label check model has no built-in default for Codex (the default
  `haiku` is a Claude alias), so Codex chooses.
- The agent host, Ask and the 5h/7d meter still use Claude Code.
- `FUDA_LIVE_CODEX=1 go test ./internal/refine -run TestCodexLive` runs the
  real binary once. It is off by default because it spends the owner's plan.

## Slice 2

The backend is chosen per Refine run. Both CLIs are resolved at startup and
the manager keeps one runner per backend.

- `refine.backend` is now the default only. A start without a choice uses it.
- `POST /api/v1/tasks/{id}/refinements` takes an optional body
  `{"backend": "claude" | "codex"}`. An unknown name is 422, a CLI that was not
  found is 503 with its reason. `GET /api/v1/refine/status` lists both
  backends with their availability and the default.
- Automatic refine uses the project's `refine_auto_backend` ("claude",
  "codex", or empty for the server default).
- The Refine button runs the default with one click, so the common path has no
  extra step. When both CLIs exist, a small menu next to it starts the other.
  If the default CLI is missing, the click uses the one that was found.
- Models are kept per backend, because a Claude alias means nothing to Codex.
  The Claude settings keep their keys (`refine_model`, `refine_check_model`,
  `refine.model`, `refine.check_model`). Codex has `refine_codex_model`,
  `refine_codex_check_model`, `refine.codex_model` and `refine.codex_check_model`.
  A model is probed with the CLI it belongs to. `refine.model` used to apply to
  codex too when `refine.backend` was `codex`. It is now Claude only, so move
  such a value to `refine.codex_model`.
- Each refinement stores its `backend`. Proposal and failure comments are
  written by actor `claude-code` or `codex`, and the card says which CLI ran.
  Retry runs on the same CLI.

## Slice 5

Plan usage, auto resume and Web Push work for Codex sessions.

- The Codex translator turns `account/rateLimits/read` (asked once the thread
  is ready, and again after a `usageLimitExceeded` error) and the sparse
  `account/rateLimits/updated` into the same `rate_limit_event` Claude prints.
  The store, the resume time and the push therefore need no Codex branch.
  The reads use string ids (`rl-N`) so the numbering of the conversation's
  requests is unchanged.
- Codex has a primary and a secondary window with their length in minutes. A
  window of 300 minutes is filed as `five_hour` and one of 10080 minutes as
  `seven_day`, which is what ChatGPT Plus reports. Windows of other lengths are
  not shown rather than shown under a wrong name.
- Plan usage is per backend. `GET /api/v1/agent-sessions/rate-limit` takes
  `backend` (default `claude`), the meters of a session ask for its backend,
  and the automatic start only stops on a rejection of its own backend.
- A window at 100% with a reset time is `rejected` and sets the resume time
  (the later reset when both are used up). Without a reset time the event stays
  `allowed`: the session is not resumed automatically, as decided.
- The text of the Codex limit error ("You've hit your usage limit ...") names
  no parsable reset time, so it never sets a resume time by itself.
- The fixture `internal/agent/codex/testdata/rate_limits_read.json` is a real
  answer. A real rejected update has not been captured (it needs a used-up
  plan), so that shape is built from the schema in the unit tests.
