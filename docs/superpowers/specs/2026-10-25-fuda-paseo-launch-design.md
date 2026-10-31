# fuda Paseo launch: design for the agent launching part of slice 4

Date: 2026-10-25. Status: implemented.

Agent sessions that run inside fuda (see
[the agent sessions design](2026-10-31-fuda-agent-sessions-design.md)) run
next to "Start in Paseo", which stays as the fallback.

Refines the "agent launching" item of section 5 (slice 4) of
[the fuda design](2026-10-24-fuda-design.md) and adds to the task detail
and project settings screens of
[the web UI design](2026-10-24-fuda-web-design.md). Everything in those
documents still applies unless this one says otherwise. The other slice 4
items (offline write queue, webhook delivery) are not part of this
document.

## 1. Intent

Today the owner starts an agent on a task by pressing "Copy launch text"
in fuda, switching to Paseo, pressing "New workspace", picking the
repository, and pasting. The owner tried this several times on the first
day of real use and found it tedious. The worst part is picking the
repository again: fuda already shows one project, but Paseo preselects
whatever repository was used last, and a repository that was never
opened in Paseo has to be registered first.

This design adds a "Start in Paseo" action to a task. fuda knows the
project's repository, so the owner only confirms the prompt and the
model and presses Start. The fuda server runs the Paseo CLI on the same
MacBook, so the action works the same from the MacBook browser and from
the iPhone.

The goal is to make starting easier, nothing more. After the start the
owner talks to the agent in the Paseo app as usual. Showing the agent's
progress inside fuda would be nice but is optional and not part of this
design.

## 2. Goals, non-goals, anti-goals

### Goals

- A project can store the path of its repository on the MacBook.
  Projects without one show no start action.
- From the task detail (button, and `Shift+S` in the list and the detail)
  the owner opens a start dialog, edits the prompt if needed, picks the
  provider, model and thinking level, and starts an agent with one more
  click or `Cmd+Enter`.
- The agent always starts in a new Paseo worktree of that repository.
  The owner confirmed this: creating a worktree later inside a Paseo
  session breaks Paseo's diff view, so every start gets its own worktree.
- After a successful start fuda moves the task to the project's first
  `in_progress` status and records a comment with the Paseo agent ID,
  provider, model and thinking level. The owner asked for fuda to move
  the status rather than leaving it to the agent.
- The same flow works on the iPhone layout (bottom sheet).

### Non-goals

- Showing the agent's progress or state in fuda. The agent carries a
  `fuda_task` label (section 4.4) so this can be added later.
- Projects that span several repositories. The owner expects this some
  day. Today every project maps to one repository, so the field is a
  single path.
- Choosing the Paseo permission mode from fuda (section 4.5).
- Starting agents from the CLI or MCP. The action is for the owner's
  triage in the web UI. Agents starting agents is out of scope.
- Opening the agent automatically after the start, and deep links into
  the Paseo mobile app.
- Starting agents on other machines through Paseo's `--host`.

### Anti-goals

- A start flow that takes more steps than the copy and paste it
  replaces.
- Moving the task to in progress, or writing the comment, when the agent
  did not start.

## 3. Constraints

- The fuda server runs as a launchd user agent (`deploy/launchd/`). Its
  `PATH` does not include the mise shims, so `paseo` is not found by name
  unless configured (section 4.6).
- Paseo CLI 0.13.0 talks to the local daemon through `~/.paseo`. If the
  daemon is not running, every `paseo` command fails with a JSON error
  (`DAEMON_STATE_READ_FAILED`, for example).
- The web UI reaches the server over Tailscale with an optional bearer
  token (`token` in `config.toml`). The new endpoints sit under
  `/api/v1/` and get the same auth, and they also require that a token
  is configured at all (section 4.6).
- Section 4.12 of the main design still holds: no tracker ID is written
  into the tracked repository. The prompt contains the display ID, which
  is the point of the launch text. Paseo titles, labels, and local
  worktree branch names are not pushed, so they may contain the ID.

## 4. Decisions

### 4.1 Repository path on the project

The refine feature (FUDA-9, [refine design](2026-10-25-fuda-refine-design.md))
already added `projects.repo_path`: nullable, `*string` in
`model.Project` and the project inputs, an empty string clears it, and
the store accepts only an absolute path to an existing directory. The
project settings screen already has a "Local repository path" field.
This design reuses that field as is. The only addition is
`fuda project update --repo-path PATH` in the CLI (an empty value
clears), so the field can be set without the UI.

### 4.2 Start dialog

The approved mockup is
`.superpowers/brainstorm/82954-1792935338/content/launch-dialog.html`
(local only). In words:

- The task detail header gets a "Start in Paseo" button before "Copy
  ID", shown only when `GET /api/v1/paseo/status` reports `available`
  (section 4.6), the task's project has a `repo_path`, and the task's
  status category is not `done` or `canceled` (the owner's decision:
  finished tasks are not restarted from fuda). `Shift+S`
  opens the dialog for the selected task in the list and for the open
  task in the detail. The key is free today. The help overlay lists it.
  When the button is hidden, `Shift+S` shows a toast with the reason
  ("Set the repository path in project settings", "Finished tasks
  cannot be started", or the status reason).
- The dialog shows the title "Start FUDA-42 in Paseo", the repository
  path with "new worktree", and these fields:
  - **Prompt**: a textarea prefilled with the launch template from
    preferences (`renderLaunchText`, same output as "Copy launch text").
    Edits apply to this start only.
  - **Provider**, **Model**, **Thinking**: selects filled from
    `GET /api/v1/paseo/providers` (section 4.3). Changing the provider
    resets the model to that provider's first model. Changing the model
    resets thinking to the model's default. Only providers with
    status `available` are listed.
- The last provider, model and thinking are remembered in preferences
  (`fuda.preferences.v1`, per device) and preselected when they are still
  offered.
- Start (`Cmd+Enter`) and Cancel (`Esc`). While starting, Start shows a
  spinner and the fields are disabled.
- On success the dialog changes to a short result view: "Started agent
  `<agent id>`" and an "Open in Paseo Desktop" button (section 4.7),
  plus Close. The task detail shows the new status and comment through
  the normal query refresh.
- On failure the dialog stays open with the error message from the
  server and the fields enabled, so the owner can retry.
- On the phone layout the dialog is a bottom sheet with the same fields.
  "Open in Paseo Desktop" is hidden there.
- The button is hidden while the app is offline, and `Shift+S` shows the
  toast "You are offline" (web design 4.10).

### 4.3 Server: provider list

`GET /api/v1/paseo/providers` returns

```json
[{"id": "claude", "label": "Claude", "default_mode": "auto",
  "models": [{"id": "claude-opus-5-5", "label": "Opus 5.5",
              "thinking": ["low", "medium", "high"],
              "default_thinking": "medium"}]}]
```

The server runs `paseo provider ls --json`, keeps providers with status
`available`, then runs `paseo provider models <id> --json` for each.
Checked against Paseo 0.13.0: `provider ls` gives `provider`, `label`,
`status` and `defaultMode`, and `provider models` gives `id`, `model`
(the label), `thinkingOptionIds` and `defaultThinkingOptionId` per model.
A model with no thinking options gets an empty list, and the dialog
hides the Thinking select for it. `paseo provider ls` gives mode labels
only, so each provider also gets `modes: [{"id", "label"}]` from the
`AvailableModes` of the newest existing agent of that provider (`paseo
ls -g --json`, then `paseo inspect <id> --json`). A provider with no
agent yet gets an empty list, and the dialog hides the Mode select. The
result is cached in memory for 10 minutes. A failed run is not cached.
Errors map to 503 with the Paseo error message, so the dialog can show
"Paseo is not reachable: ...".

### 4.4 Server: start

`POST /api/v1/tasks/{id}/paseo-start` with actor header and body
`{"prompt": "...", "provider": "claude", "model": "claude-opus-5-5",
"thinking": "medium"}`. `prompt` is required and not blank, and the
other three are optional. The steps are:

1. Load the task and its project. 404 if missing. 422 if the project has
   no `repo_path`, the directory does not exist on the server, or the
   task's status category is `done` or `canceled`.
2. Run

   ```
   paseo run --no-wait --json \
     --cwd <repo_path> --new-workspace worktree \
     --title "<display id> <task title>" \
     --label fuda_task=<display id> \
     [--provider <p>] [--model <m>] [--thinking <t>] \
     -- <prompt>
   ```

   with a 60 second timeout. A non-zero exit or a JSON error maps to 502
   with Paseo's message. Arguments are passed as an argv list, never
   through a shell, and the title uses the `--title=<value>` form so a
   title starting with `-` is not read as a flag. The server's HTTP
   write timeout must stay above this 60 seconds.
3. Only after `paseo run` succeeded, in one store transaction: add the
   comment and, if the task's status category is `backlog`, `todo` or
   `waiting` (the dialog opens only after the owner confirms starting a
   waiting task), move the task to the project's first `in_progress`
   status by position. If the project has no `in_progress` status, only the comment
   is written. Both carry the request's actor.
4. Return `{"agent_id": "...", "task": <task detail>}`.

The comment text (English, like other generated text):

```
Started in Paseo: agent `<agent id>` (claude / claude-opus-5-5 / medium), new worktree of `<repo_path>`.
```

Unset provider, model, or thinking are written as `default`. When a mode
is sent (always, from the web UI), ` / <mode id>` follows the thinking
value inside the parentheses.

If step 3 fails after the agent started, the response is 500 and still
includes `agent_id`, so the dialog can say "Agent started, but the task
was not updated" instead of inviting a second start.

Only one start per task runs at a time. A second request for the same
task while one is in flight gets 409 (an in-memory lock in the server,
keyed by task ID). This covers a double click and two devices pressing
Start together. A later start on a task that was already started is
allowed: the owner may want a second attempt. If the response is lost
(network error after the POST), the dialog says the agent may have
started and asks the owner to check Paseo before retrying. Request IDs
for idempotency are not worth it for one user.

The Paseo runner sits behind a small interface in a new
`internal/paseo` package (`Providers(ctx)`, `Run(ctx, RunInput)`,
`Open(ctx, agentID)`), so server tests use a fake and never call the
real CLI. The `internal/paseo` tests run a stub script in place of the
binary to check argument building and JSON parsing.

### 4.5 Permission mode

Revised after the first real start (2026-10-26, owner's decision). The
dialog offers a **Mode** select. Its options come from the provider's
modes (section 4.3), its initial value is the provider's default mode,
and the last choice is remembered per device like provider and model.
fuda always passes `--mode <id>` with the mode the dialog shows (the
provider's `default_mode` when the provider lists no modes). The second
real start showed why: without `--mode`, `paseo run` starts Claude in
`default` ("Always Ask") even though `paseo provider ls` reports `auto`
as the default, and the agent stopped at its first MCP call. The first version refused to pass a mode at all, but the
owner pointed out that this protects nothing: Paseo itself is reachable
over Tailscale, and the start endpoint already requires the server token
(section 4.6), so choosing a mode in fuda grants nothing that a paired
Paseo client cannot already do.

### 4.5a What the first real start taught

- The agent ID could not be read from `paseo run --json` output. Each
  start now adds a second, unique label `fuda_start=<ULID>`. When the
  output has no ID, fuda runs `paseo ls -g --label fuda_start=<ULID>
  --json` and takes the one agent it returns. Only when that also fails
  is the start reported as unconfirmed.
- A server started from inside a Paseo agent (previews always are)
  inherits `PASEO_AGENT_ID` and `PASEO_AGENT_CWD`, and Paseo then creates
  the new agent as a child of the calling agent. fuda removes both
  variables from the environment of every `paseo` call.
- The workspace showed Paseo's generated name (`tender-llama`). After a
  successful start fuda renames the workspace to `<display id> <task
  title>`: it reads the agent's `Cwd` with `paseo inspect <id> --json`,
  finds the workspace with that `cwd` in `paseo workspace ls --json`, and
  runs `paseo workspace rename <workspace id> <title>`. A rename failure
  is logged and does not fail the start. The worktree directory and the
  branch keep Paseo's generated names, because agents push branches and
  a branch name with the tracker ID would reach the public repository
  (main design 4.12).

### 4.6 Server configuration

New table `[paseo]` in `config.toml` with key `path`, env
`FUDA_PASEO_PATH`, following `[refine] claude_path`. The binary is
resolved at start-up like refine's `Resolve`: the configured path (an
error if it does not exist, so a typo is visible), then `PATH`, then
`/Applications/Paseo.app/Contents/Resources/bin/paseo`. The `paseo` on
the owner's `PATH` is a mise shim that launchd cannot use, so the app
location is the one that normally wins and no config is needed. When
nothing is found, the server logs one warning at start-up and the Paseo
endpoints return 503 with the reason.

`paseo` is invoked with `HOME` inherited from the server process (launchd
sets it for user agents), so it finds `~/.paseo` without `--home`.

**A token is required.** The Paseo endpoints (sections 4.3, 4.4, 4.7)
are enabled only when the server has a `token`. Without one they return
403 "Starting agents requires a server token". This is the owner's
decision: the existing API only edits tracker data, but these endpoints
run commands on the MacBook, so other devices on the tailnet must not
reach them without the token. Agents on the MacBook itself are not the
threat here, because they can run `paseo` directly.

`GET /api/v1/paseo/status` (not gated, so the UI can explain itself)
returns `{"available": true, "reason": ""}` or `{"available": false,
"reason": "<plain words>"}`, the same shape as `GET /api/v1/refine/status`.
The reasons are "Starting agents requires a server token" and "Paseo
CLI not found: tried ...". The web UI hides the start button when
`available` is false. `Shift+S` then shows a toast with the reason, and
project settings shows the reason under the "Local repository path"
field.

The recommended place for the token is `~/.config/fuda/config.toml` as a
real file outside dotfiles, with mode 600. The owner agreed: the file
holds only machine-specific values (`token`, and maybe `mcp_remote` or
a `[paseo]` or `[refine]` path), so there is nothing in it worth sharing through dotfiles,
and one file serves the server, the CLI and `fuda mcp stdio`. Environment
variables would spread the token over the launchd plist, the shell
profile (which is in dotfiles) and `~/.claude.json`. 1Password CLI does
not fit because the launchd server cannot wait for an unlock. No
`token_file` key is added. `deploy/README.md` gets these steps.

### 4.7 Open in Paseo Desktop

`POST /api/v1/paseo/agents/{agent_id}/open` runs `paseo agent open <id>`.
It opens the agent on the MacBook's Paseo Desktop, whichever device
pressed the button, which is why the phone layout hides the button. The
start itself never opens anything. The owner chose this: opening is a
convenience and the agent already appears in every Paseo client.

### 4.8 Paseo project registration

It is not known whether `paseo run --cwd <dir> --new-workspace
worktree` registers a directory Paseo has never seen. To be correct
either way, the start endpoint always calls `paseo project ls --json`
first and runs `paseo project create <repo_path>` when the path is not
listed. Both branches are covered by `internal/paseo` stub tests.

### 4.9 Documentation and plan hygiene

- Main design: remove "Automatic launching of agent sessions from the
  tracker" from the non-goals and point section 5 item 4 "agent
  launching" to this document.
- Web design 4.6 and the task detail section: one-line pointers to
  this document.
- `AGENTS.md` status paragraph and the README, when the feature is
  merged.

## 5. Left to the builder

- Exact JSON shape of `paseo run --json` and the field that holds the
  agent ID. Check it against the real CLI before writing the parser.
- Which flags `paseo run` needs to keep the worktree slug and branch name
  readable (Paseo's own default is fine unless it is unusable).
- Styling of the dialog and bottom sheet, following the existing detail
  pane and sheet components.
- Whether the provider cache is refreshed in the background or on
  demand.
- Wording of error messages.
