# fuda refine objection: warning when a task no longer fits the code

Status: approved in conversation on 2026-10-30. Refines the refine design
(`2026-10-25-fuda-refine-design.md`), which wins where this document is
silent.

## 1. Intent

Refine assumes the task is worth doing and only makes it clearer. In
practice a task in a backlog often stops fitting the project while it
waits. Its text was right when written, but later changes overtook it:
the feature was built some other way, the screen it talks about was
removed, or the project went in a direction the task contradicts. The
owner has seen this many times in work trackers. fuda is young and it
has not happened here yet, so this is built ahead of need, kept small.

Pressing Refine means the owner still cares about the task, so asking
"is this still needed?" is useless. What helps is the AI pointing out,
with evidence from the repository, that the task no longer matches the
code. The owner then decides whether to cancel it, rewrite it, or go on.

## 2. Goals, non-goals, anti-goals

### Goals

- During a normal refine run, the AI also checks the task against the
  repository. When it finds evidence of one of the cases in 3.1, the
  proposal carries an **objection**: which case, why, and the files
  that show it.
- The proposal is still produced and can be applied as usual. The
  objection is a warning next to it, not a replacement.
- The objection is visible in the web UI proposal card and in the
  proposal comment text, so CLI and MCP readers see it too.

### Non-goals

- A separate "check" button or action. The check is part of Refine.
- A button that cancels the task. The owner changes the status by hand.
- Checking against other fuda tasks (past decisions recorded as
  canceled tasks, duplicates). That needs task search from inside the
  run, and probably semantic search. Left for later, next to the
  duplicate detection task the refine design already split off.
- Reading git history. The run keeps its read-only tools (Read, Grep,
  Glob), so the check is against the current state of the repository.
- Objections based on age alone ("created six months ago, still
  needed?").

### Anti-goals

- Objections without evidence. A wrong warning costs the owner more
  than a missed one, so the AI raises one only when it can name the
  files that show it.
- The objection leaking into the task body on Apply. The body is the
  task, the objection is the AI's opinion about it.
- Weakening the refine confinement (refine design 4.3 and 7) to get
  more context.

## 3. Decisions

### 3.1 What counts

Exactly three kinds, each needing evidence from the repository:

| kind | meaning |
|---|---|
| `resolved` | what the task asks for already exists, or the problem is already solved another way |
| `gone` | the feature, screen, file or behavior the task is about no longer exists |
| `conflict` | the task's premise or direction contradicts the current code or a decision recorded in the repository's documents |

For `conflict` the objection says what contradicts what. It does not
say whether to cancel or rewrite. That is the owner's call.

When the project has no `repo_path`, there is nothing to cite, so no
objection is raised. The prompt does not ask for one and the server
drops any it gets (3.3).

### 3.2 Prompt

The prompt template (`internal/refine/prompt.tmpl`) gains, only when a
repository is available, a rule along these lines:

- Before refining, check whether the task still fits the repository.
  If you find clear evidence that it is already resolved, that what it
  is about no longer exists, or that it contradicts the current code or
  a decision recorded in the repository's documents, fill `objection`
  with the kind and a short reason in the output language that cites
  the file paths. Otherwise leave `objection` out. Do not object on
  age, doubt, or missing information. Missing information is a blank
  in the body, as before.
- Refine the task as usual either way.

Exact wording is left to the builder.

### 3.3 Output and data

The JSON schema passed to `claude -p` (`outputJSON` in
`internal/refine/claude.go`) gains an optional `objection` object:
`{"kind": string, "reason": string}`. The prompt names the three kinds,
but the schema keeps `kind` a plain string rather than an `enum` and
marks neither field required, so an off-list kind or a missing field
cannot fail claude's schema check and with it the whole run (see below). `title` and `body`
stay required.

`refine.Output` gains the objection. An objection with an unknown kind
or an empty reason is dropped, not treated as `invalid_output`, so a
sloppy objection never costs the owner the proposal. (Designer's call.)
The manager also drops it when the project has no `repo_path`.

New migration (do not edit earlier ones): `refinements` gains two
nullable columns, `objection_kind` and `objection_reason`, set on
success when there is an objection. The task detail payload's
`refinements` entries expose them (`objection_kind`,
`objection_reason`, plus the derived `objection_label`), so MCP `get_task` and the generated TypeScript
types carry them. OpenAPI is regenerated.

Apply is unchanged: it writes `proposed_title` and `proposed_body` and
ignores the objection.

### 3.4 Proposal comment

When there is an objection, the comment body (`ProposalComment`) puts it
first, so a reader sees it before the proposal:

```
Refine proposal

**Objection (<kind label>):** <reason>

**Title:** <proposed title>

<proposed body>
```

Kind labels are fixed English like the other fixed strings (refine
design 4.4): `already resolved`, `target gone`, `conflicts with the
repository`. Without an objection the comment is unchanged. When the
reason has more than one line (a list, say), it starts its own
paragraph after `**Objection (<kind label>):**` instead of following it
on the same line.

The labels live only in Go (`ObjectionKind.Label`). The `refinements`
entries expose the current one as `objection_label`, and the web UI
shows that instead of keeping its own table.

### 3.5 Web UI

The proposal card (`web/src/features/refine/RefineCard.tsx`) shows the
objection above the proposed title as a warning box: the kind label as
a heading and the reason rendered as Markdown. It uses the existing
warning color token (`--warn`, as the open questions box does). The card, its Apply button, and its folding for
applied or superseded proposals are otherwise unchanged. An applied or
superseded card keeps the box inside its fold, and its "Refine proposal"
heading (an h4) sits inside the `<summary>` so the box's h5 never
follows a missing level.

Nothing else in the UI changes: no badge in the task list, no change
to the completion toast or notification.

## 4. Left to the builder

- Prompt wording within 3.2.
- Go type names for the objection, and the kind constants.
- Styling of the warning box and the wording of the UI kind labels, as
  long as the comment labels in 3.4 stay as written.
- Whether the run log or events carry the objection.

## 5. Designer's calls to confirm while reading

- Objection is part of Refine, never a separate action, and never
  cancels the task.
- Only three kinds, evidence required, no objection without a
  repository.
- A malformed objection is dropped, the proposal survives.
- Stored as two columns on `refinements`, not in the body, not applied.
- Other fuda tasks and git history are out of scope.
