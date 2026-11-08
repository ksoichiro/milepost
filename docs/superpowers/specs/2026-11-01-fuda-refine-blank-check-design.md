# fuda refine blank check: open questions that stand on their own

Status: approved in conversation on 2026-11-01. Refines the refine design
(`2026-10-25-fuda-refine-design.md`, section 4.4) and reuses the server
settings of the refine model design (`2026-10-27-fuda-refine-model-design.md`).
Those documents win where this one is silent.

## 1. Intent

Refine leaves blanks (`**[要確認: …]**`) where a fact is missing, and the
web UI lists them apart from the body as "Open questions" (open questions
design 3.2). The prompt already asks for labels that can be answered
without reading the body, yet the owner keeps meeting labels that only make
sense next to the body: "which one should we use?", "is this behavior
intended?", a label that leans on "the above". No concrete example was kept,
but it happens often enough to be worth fixing.

The owner chose two measures: tighten the prompt where it can be improved,
and have a second, cheap Claude call check every label before the proposal
is returned, rewriting the ones that do not stand on their own.

## 2. Goals, non-goals, anti-goals

### Goals

- Each blank label in a proposal reads as a complete question when shown
  alone as one line of the Open questions list.
- After the refine run, when the proposed body has at least one blank, a
  checker call reads the body and the labels and rewrites the labels that
  do not stand on their own. fuda replaces only those labels in the
  proposal. The owner sees the corrected proposal as the normal proposal.
- The checker model is `haiku` unless set otherwise. It can be changed from
  Preferences, `config.toml` (`[refine] check_model`) or the environment
  (`FUDA_REFINE_CHECK_MODEL`), like the refine model.
- The prompt rule for blanks says plainly that the label is shown alone in a
  list, and forbids words that point back into the body.

### Non-goals

- Checking anything but the labels: the title, the rest of the body, the
  objection.
- Adding, removing or merging blanks. The checker only rewrites labels.
- Showing the owner which labels were rewritten, or keeping the labels
  refine first wrote. The proposal comment and the stored proposal carry
  the corrected text only.
- Switching the check off. (Designer's call: the cost is one short Haiku
  call per refine that has blanks. A switch can be added later if needed.)
- Checking blanks the owner writes by hand, or blanks in bodies refined
  before this change.

### Anti-goals

- A refine that fails, or loses its proposal, because the check failed. The
  check is a best-effort improvement: any checker failure keeps the
  proposal exactly as refine returned it.
- A checker that changes the body beyond the labels it was asked about.
  fuda does the replacement itself, so the checker never returns a body.
- A rewritten label that refers to the body ("上記の", "この", "それ").

## 3. Constraints

- The refine argv is pinned by a test (`internal/refine/claude_test.go`).
  It stays as it is. The checker has its own argv, pinned the same way.
- The checker keeps refine's confinement (`--restricted`, `--safe-mode`,
  empty MCP config, no session persistence, no slash commands,
  `--permission-mode dontAsk`, `--permission-prompts none`) and gets no
  tools (`--tools ""`). It runs in an empty temporary directory, as the
  model probe does. It needs only the text it is given.
- Only `fuda server run` opens SQLite. The setting lives in the `settings`
  table and goes through `GET` and `PATCH /api/v1/settings`.
- `config.Load` rejects unknown keys. `check_model` becomes a known key of
  `[refine]`.

## 4. Decisions

### 4.1 Where the check runs

The refine manager runs the checker after `Runner.Run` succeeds and before
the proposal is stored. The refinement stays in its running state during
the check, so the UI needs no new state. The check runs in the same
concurrency slot as the refine run it belongs to.

The checker is skipped when the proposed body has no blank. It is also
skipped when refine is cancelled or the server is shutting down. An
objection does not change this: the proposal is refined as usual either
way, so its blanks are checked too.

The checker's 2 minute timeout (4.3) is its own, on top of the refine
timeout, not a share of it. (Designer's call: the refine timeout bounds
the large model's work, and a run that used most of it should still get
its labels checked.)

### 4.2 Finding the blanks in Go

A blank is the same thing the web UI finds (`web/src/features/refine/blanks.ts`):
strong text whose content starts with `[` and ends with `]`, outside code,
and outside the "Original text" fold. The label is the part after the first
`:` or `：` that is not inside a code span. In a fresh proposal the
"Original text" fold is not there yet, because Apply adds it.

The Go port mirrors `labelOf` exactly: the colon is searched only before
the first backtick, and a marker without such a colon has its whole inner
text as the label. The labels sent to the checker are then the ones the
Open questions list will show.

Go needs only enough of this to find the labels in a proposed body and to
replace a label in place. A full Markdown parser is not required. Skipping
fenced code blocks and inline code spans is enough. (Builder's call how,
provided a marker quoted in code is left alone, as the web UI does.)

### 4.3 The checker call

The checker runs
`claude -p --output-format json --json-schema <schema> --model <check model>`
with the confinement flags in section 3, a fixed timeout of 2 minutes
(designer's call: a Haiku call on one body takes seconds), and the prompt
on stdin.

The prompt (an English Go template next to `prompt.tmpl`) gives:

- the output language of the refine run,
- the proposed title and body, marked as untrusted data as in refine's
  prompt,
- the labels, numbered in the order they appear in the body,
- the rule: the owner sees each label alone, as one line of a list, with
  no body around it. A label passes when a reader who has not seen the
  body knows what is asked and what kind of answer is wanted. It names the
  thing it asks about (the file, screen, setting, command or behavior by
  name) and, for a choice, the options. It does not point into the body
  with words such as "the above", "this", "that", "it" or their
  equivalents in the output language. A label for a choice also fails
  when the body names the options or recommends one and the label leaves
  an option name out or does not say which option is recommended. The
  rewrite names every option and marks the recommended one right after its
  name, using only what the body states. A label that asks for a single
  fact is left as it is.
- the instruction: for each label that fails, return a rewrite in the
  output language that passes, using facts from the body only. Leave
  passing labels out.

The schema is
`{"rewrites": [{"index": <number, 1-based>, "label": <string>}]}`.
An empty list means every label passes.

### 4.4 Applying the rewrites

For each rewrite with a valid index and a non-empty label, fuda replaces
that blank's label. It keeps the marker's prefix (`TBD:`, `要確認:`) and
the surrounding `**[` and `]**`. A marker without a prefix has its whole
inner text replaced, and no prefix is added. A rewrite whose label
contains `]`, `**` or a line break is dropped, because it would break the
marker. Backticks are allowed, so a rewrite may name a file or setting as
code. Rewrites
with an unknown or repeated index are dropped. Everything else in the body
stays byte for byte.

If the checker fails (start error, timeout, `is_error`, exit code, output
fuda cannot read), fuda logs the failure at the same level as other refine
failures and keeps the proposal unchanged. No failure comment is written,
and the refinement succeeds as usual.

### 4.5 Prompt change for refine

Rule 19 of `internal/refine/prompt.tmpl` keeps its meaning and gains:

- that each blank's label is shown alone, as one line of a list, without
  the body,
- that the label must name the thing it asks about instead of pointing to
  it with words such as "the above", "this" or "it",
- one more pair of examples of a label that leans on the body and its
  self-contained rewrite.
- that a label for a choice keeps every option's name and marks the
  recommended option right after its name, also when the blank only asks
  the owner to confirm a recommendation. Labels that ask for a single fact
  are unchanged.

The test that pins the wording (`internal/refine/prompt_test.go`) is
updated to the new text. The refine design 4.4 rule text is updated to
match.

### 4.6 The check model setting

The setting mirrors the refine model (refine model design 4.1 to 4.7):

- Precedence: the stored setting `refine_check_model`, then
  `FUDA_REFINE_CHECK_MODEL` over `[refine] check_model`, then `haiku`.
  Unlike the refine model, there is always a value, because "Claude Code's
  default" would usually be a large model, which defeats the point.
- Format and validation are those of the refine model
  (`model.NormalizeRefineModel`), with the config error naming
  `refine.check_model` / `FUDA_REFINE_CHECK_MODEL`.
- The effective value is resolved at the start of each check, so a change
  applies to the next refine without a restart.
- API: `GET /api/v1/settings` gains `refine_check_model` (stored value or
  null) and `refine_check_model_default` (config or environment value,
  else `haiku`). `PATCH /api/v1/settings` accepts `refine_check_model`. A
  non-empty value is probed with `CheckModel` before it is stored, as the
  refine model is. `""` deletes the stored value without a probe.
- Web UI: the Preferences "Server" section gains a field "Refine check
  model" right below "Refine model", with the same Save behavior, error
  display and disabled state. Placeholder:
  `<refine_check_model_default> (default)`. Hint: `Checks that each open
  question reads on its own. A small model such as haiku is enough.`
- No CLI command and no MCP tool, as for the refine model.
- A config or environment value is checked for format at load and never
  probed, as for the refine model. If the account cannot use it, every
  check fails into the server log and proposals keep their labels as
  refine wrote them. (Designer's call: the check is best-effort, and a
  failure comment on every refine would be noise. The log line names the
  check model so the cause is easy to find.)

### 4.7 Documentation

- README: add `check_model` to the `[refine]` table
  (`FUDA_REFINE_CHECK_MODEL`, default `haiku`, web UI value wins).
- Refine design 4.4: the blank rule text follows 4.5, and a sentence points
  here for the check.
- AGENTS.md status gets a line for this feature once merged.

### 4.8 Implementation-level labels

Added after a refine left a label that only asked how to build something
(whether a function returns a count, or the caller tests a counter), which
the owner could not judge. Two measures, both chosen by the owner:

- Rule 19 of `prompt.tmpl` gains a rule: what the implementer can decide
  (return values, internal conditions, types, names, call structure) is not
  a blank. It is left out of the body or written as a plain note such as
  "decided during implementation". A blank is only for a choice that changes
  what the user sees, written so that the visible effect and the options
  show. The prompt carries one example pair: a label asking whether `Take`
  returns a count, and its rewrite asking whether auto resume stops when the
  count reaches its limit.
- The checker prompt treats such a label as failing and rewrites it into a
  question about the visible choice, only when the title or body states that
  choice. Otherwise it leaves the label out of its result. The checker still
  only rewrites labels (section 2): it does not remove the blank.

## 5. Left to the builder

- Names of Go types, files, store methods and React components.
- Whether the checker lives on `ClaudeRunner` (as a second method of
  `Runner`) or as its own type, as long as the manager can use a fake in
  tests.
- How blanks are found and replaced in Go, within 4.2 and 4.4.
- The exact checker prompt and refine rule wording, within 4.3 and 4.5.
- Test split between refine, store, config, server and web, following the
  refine model feature.
