# fuda agent defaults: server-wide defaults for the Start agent dialog

Status: approved in conversation on 2026-11-01. Refines the agent sessions
design (`2026-10-31-fuda-agent-sessions-design.md`, section 4.9) and reuses
the server settings of the refine model design
(`2026-10-27-fuda-refine-model-design.md`). Those documents win where this
one is silent.

## 1. Intent

The Start agent dialog offers Model, Effort and Mode selects and remembers
the last choices per device. Preferences can set the model refine runs on,
but nothing sets what an agent starts with. The owner wants a server-wide
default for agents, separate from the refine model, so that every device
starts from the same choices and a change made once applies everywhere.

## 2. Goals, non-goals, anti-goals

### Goals

- Server-wide defaults for the agent Model, Effort and Mode, set from
  Preferences, `config.toml` (`[agent] model`, `effort`, `mode`) or the
  environment (`FUDA_AGENT_MODEL`, `FUDA_AGENT_EFFORT`, `FUDA_AGENT_MODE`).
- The refine model setting stays as it is and independent of these.
- The Start agent dialog opens with the default unless this device chose
  something else since the default last changed (4.5).
- A model saved from Preferences is checked by a real `claude` call, as the
  refine model is.

### Non-goals

- Applying the defaults on the server when a start request leaves a value
  out. A start request without `model` still means the Claude Code default.
  The defaults only prefill the dialog, so the dialog stays the one place
  that decides what a session starts with.
- Per-project defaults.
- Model IDs or aliases beyond the dialog's choices.

### Anti-goals

- A default that does not show up on a device because that device once
  chose something.
- A saved model the account cannot use.

## 3. Constraints

- Only `fuda server run` opens SQLite. The values live in the `settings`
  table and go through `GET` and `PATCH /api/v1/settings`.
- `config.Load` rejects unknown keys. `model`, `effort` and `mode` become
  known keys of `[agent]`.

## 4. Decisions

### 4.1 Values

The choices are the dialog's (agent sessions design 4.9):

- Model: `fable`, `opus`, `sonnet`, `haiku`.
- Effort: `low`, `medium`, `high`, `xhigh`, `max`.
- Mode: `auto`, `acceptEdits`, `manual`, `plan`.

An empty value means unset. Values are trimmed and must be one of the
choices. The lists live in `internal/model`. The agent manager's list of
permission modes uses the same one. The web UI keeps its own copy in
`choices.ts`, as it does today.

`config.Load` applies the same check and fails with a message naming the
key and the variable (`agent.model or FUDA_AGENT_MODEL`), like the other
checks.

### 4.2 Where a default comes from

For each of Model, Effort and Mode, the effective default is the first
non-empty value of:

1. the stored server setting (set from Preferences),
2. the environment variable, else the `config.toml` key (applied once at
   load),
3. nothing: the dialog's "Default" for Model and Effort (the Claude Code
   default), and `auto` for Mode, as today.

### 4.3 Storage and API

Keys `agent_model`, `agent_effort` and `agent_mode` in the `settings`
table. A cleared value is a deleted row. No activity entry, not exported,
as for `refine_model`.

`GET /api/v1/settings` gains, next to `refine_model` and
`refine_model_default`:

```json
{
  "agent_model": "opus" | null,
  "agent_model_default": "sonnet" | null,
  "agent_effort": null,
  "agent_effort_default": null,
  "agent_mode": null,
  "agent_mode_default": null
}
```

The `*_default` fields are the config or environment values. The web UI
resolves 4.2 from them.

`PATCH /api/v1/settings` accepts `agent_model`, `agent_effort` and
`agent_mode`. Absent fields stay as they are, `""` clears. A value outside
the choices is 422. A non-empty `agent_model` that differs from the stored
one is probed (refine model design 4.5) and a failed probe is 422 with the
probe's message. Saving the stored model again does not probe, so changing
only the effort costs no Claude call. When refine is unavailable (no
`claude` binary), a model that would be probed is refused with 503, as for
the refine model. Every field is validated, and the probe run, before any
field is written, so a refused request changes nothing.

No CLI command and no MCP tool are added.

### 4.4 Preferences

The "Server" section gains a form "Agent defaults" below Refine model, with
the hint `Used to prefill the Start agent dialog.` and three selects,
Model, Effort and Mode, with the dialog's choices. The first option of each
is the unset value, labeled with the config value when there is one
(`sonnet (config)`), otherwise `Default` (Mode: `auto (default)`). One Save
button saves all three. It reads `Checking…` while a request is in flight,
because a changed model is probed. A server error appears under the form,
and the selects keep what was chosen.

### 4.5 The Start agent dialog

The dialog still remembers the last choices per device. It also remembers,
per field, the effective default (4.2) at the moment of that choice. When
it opens, each field shows:

- the remembered choice, when the default remembered with it equals the
  current effective default,
- otherwise the current effective default.

So a device keeps its own choice until the owner changes the default in
Preferences, and then follows the new default. A device that remembered
choices before this feature has no remembered defaults. Those are taken as
unset (empty Model and Effort, `auto` Mode), which is what the defaults
were then. A remembered choice that is no longer offered falls back as
today.

The dialog reads the settings query. While it has no data yet, the fields
show the remembered choices, and they switch to the result of the rule
above once the settings arrive, unless the owner has changed a select in
the meantime. When the settings cannot be read, the remembered choices
stay, and starting does not update the remembered defaults.

### 4.6 Documentation

- README: `[agent] model`, `effort` and `mode` in the agent table.
- Agent sessions design 4.9: a sentence pointing here.
- AGENTS.md status: a line for this feature.

## 5. Left to the builder

- Names of Go types, store methods and React components.
- Layout of the "Agent defaults" form within the existing Preferences
  styles.
- Test split between model, config, store, refine, server and web,
  following the refine model patterns.
