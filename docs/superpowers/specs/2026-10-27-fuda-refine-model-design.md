# fuda refine model: choosing the Claude model refine runs on

Status: approved in conversation on 2026-10-27. Refines the refine design
(`2026-10-25-fuda-refine-design.md`), which wins where this document is
silent.

## 1. Intent

Refine starts `claude -p` without `--model`, so every run uses whatever
model Claude Code defaults to. The owner wants to pick the model for the
whole server. In practice it will stay on Sonnet most of the time, with an
occasional switch to Opus when the tasks in front of them look hard. A
switch should take effect on the next refine, from any device, without
restarting the server.

This is also fuda's first server-wide setting that the web UI can edit.
The refine design kept the global language in `config.toml` because no
such screen existed. This design adds the screen but moves nothing else
onto it.

## 2. Goals, non-goals, anti-goals

### Goals

- One server-wide refine model, set in `config.toml` (`[refine] model`),
  in `FUDA_REFINE_MODEL`, or from the web UI.
- The value may be a full model ID (`claude-opus-5-5`) or a Claude Code
  alias (`opus`, `sonnet`, `haiku`). Aliases follow the newest model of
  that family because Claude Code resolves them (verified: `sonnet`
  resolved to `claude-sonnet-5-5` on 2026-10-27). fuda keeps no model list
  of its own.
- When no model is set anywhere, fuda passes no `--model` and Claude Code's
  default applies, exactly as today.
- A value saved from the web UI is checked by a real `claude` call before
  it is stored, so a typo is caught at the moment it is made.
- A refine that fails because of the model says so in fuda's words and
  points at where to change it.

### Non-goals

- Choosing a model per refine run was originally out of scope. Automatic
  selection is specified in `2026-11-21-fuda-refine-difficulty-design.md`.
- Per-project models.
- Moving the global refine language (or any other `config.toml` key) into
  the web UI. The new screen section makes that easy later.
- Probing `config.toml` or environment values at startup. The server rarely
  restarts, but preview servers start often, and a probe on every start
  would spend usage for nothing.

### Anti-goals

- A saved value that silently does not work. Either the save is refused
  with Claude's message, or (for config values) the first failing refine
  explains the cause.
- A model value that can smuggle another flag into the `claude` command
  line.

## 3. Constraints

- Only `fuda server run` opens SQLite. The web UI value lives in the
  database and is read and written through the HTTP API.
- The refine argv is pinned by a test (`internal/refine/claude_test.go`).
  The pinned list stays as it is when no model is set.
- `config.Load` rejects unknown keys. `model` becomes a known key of
  `[refine]`.

## 4. Decisions

### 4.1 Where the value comes from

The effective model is the first non-empty value of:

1. the stored server setting (set from the web UI),
2. `FUDA_REFINE_MODEL`, else `[refine] model` in `config.toml` (the usual
   environment-over-file rule, applied once at load),
3. nothing: omit `--model`.

Clearing the field in the web UI deletes the stored value, which falls back
to the config value. The refine manager resolves the effective model at
the start of every run, so a change applies to the next run without a
restart. Runs already in progress keep the model they started with.

### 4.2 Value format

A model value is trimmed, then must be 1 to 100 characters from
`[A-Za-z0-9._:\[\]-]` and must not start with `-`. The leading `-` rule
keeps a value from being read as a flag. The character set covers IDs,
aliases and suffixes such as `sonnet[1m]`. `config.Load` applies the same
check and fails with a message naming `refine.model` / `FUDA_REFINE_MODEL`,
like the existing `timeout` and `max_concurrent` checks. Beyond format,
config values are not checked until a refine uses them (section 4.6).

When a model is set, the runner appends `--model <value>` to the pinned
argv. The argv test gains a case with a model set.

### 4.3 Storage

A new migration adds a key-value table for server settings:

```sql
CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_by TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
```

The refine model is the key `refine_model`. A cleared value is a deleted
row. No activity entry is written. Activity belongs to tasks, and a
settings change has no task. `updated_by` comes from `X-Milepost-Actor`.

Settings are not part of export and import. A snapshot is the tracker's
content, and the setting is one field the owner can set again after a
restore. (Designer's call.)

### 4.4 API

- `GET /api/v1/settings` returns
  `{"refine_model": "opus" | null, "refine_model_default": "sonnet" | null}`.
  `refine_model` is the stored value. `refine_model_default` is the value
  from config or environment, shown as the placeholder.
- `PATCH /api/v1/settings` with `{"refine_model": "opus"}` checks the
  format, probes the model (4.5), stores it and returns the same body as
  GET. `refine_model` is required in the body, and `{"refine_model": ""}`
  deletes the stored value without a probe. A format error and a failed probe answer 422 with a message the
  UI shows as is. When refine is unavailable (no `claude` binary), a
  non-empty value is refused with 503 and the unavailability reason,
  because it cannot be checked.
- `GET /api/v1/refine/status` gains `model`: the effective model, or null
  when Claude Code's default applies.

The OpenAPI document and the typed client in `internal/client` gain the
new operations, as for every other endpoint. No CLI command and no MCP
tool are added. The owner sets this from the web UI or the config file.

### 4.5 The probe

The probe runs `claude -p --model <value> --output-format json` with the
same confinement flags as refine (`--restricted`, `--safe-mode`, empty MCP
config, no session persistence, no slash commands), no tools, a fixed
prompt (`Reply with OK.`), a temporary working directory, and a 60 second
timeout. It counts as one of `max_concurrent` slots only if that is easy;
otherwise it runs outside the limit. (Builder's call.)

The result is classified with the existing refine rules. `is_error` with
"issue with the selected model" in `result` means the model is unknown or
not available to the account. Claude's own text ends with "Run --model to
pick a different model", which means nothing in fuda, so the 422 message
is fuda's: `Claude cannot use model "<value>". Check the name, or try an
alias such as sonnet or opus.` Auth and usage-limit failures reuse the
refine reasons. Any other failure is a 422 with the refine "other" reason
and detail. A probe takes about two seconds and a fraction of a cent
(measured 2026-10-27 with `sonnet`).

### 4.6 Refine failures caused by the model

`classify` recognizes the same "issue with the selected model" result and
reports kind `api_error` with the reason
`Claude cannot use model "<value>". Change Refine model in Preferences, or refine.model in config.toml.`
No new error kind is added. This is the only check a config or environment
value gets.

Recorded sample: `internal/refine/testdata/` gains `unknown-model.json`,
the stdout of `claude -p --model no-such-model-xyz --output-format json`
(exit 1, `is_error: true`, `terminal_reason: "api_error"`). Record it from
the real binary rather than writing it by hand.

### 4.7 Web UI

The Preferences screen gains a section headed "Server", below the existing
fields, with one line of hint text saying these settings apply to every
device. It holds one field, "Refine model":

- A text input. Placeholder: `<refine_model_default> (default)` when the
  config has a value, otherwise `Claude Code default`.
- Hint under the field: `An alias such as sonnet or opus, or a model ID
  such as claude-sonnet-5-5.`
- Saving uses an explicit Save button, not autosave, because a save costs
  a Claude call and takes a few seconds. The button shows a busy state
  while the probe runs. On 422 or 503 the server message appears under the
  field and the input keeps the typed value. On success the field shows
  the stored value.
- Clearing the input and saving removes the stored value.
- When refine is unavailable, the field is disabled and shows the
  unavailability reason, like the Refine button does.

The existing Preferences fields stay browser-local and unchanged.

### 4.8 Documentation

- README: add `model` to the `[refine]` table (`FUDA_REFINE_MODEL`, no
  default, alias or ID, web UI value wins).
- The refine design's paragraph about the global language living in
  `config.toml` gets a sentence pointing here for the model.
- AGENTS.md status gets a line for this feature once merged.

## 5. Left to the builder

- Names of Go types, store methods and React components.
- Whether the probe lives on `ClaudeRunner` or next to it, and whether it
  shares a concurrency slot (4.5).
- Exact layout and styling of the "Server" section, within the existing
  Preferences styles.
- Test split between store, refine, server and web, following the
  existing patterns for refine.
