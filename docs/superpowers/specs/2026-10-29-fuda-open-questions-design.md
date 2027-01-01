# fuda open questions: listing and answering refine blanks

Status: approved in conversation on 2026-10-29. Refines the refine design
(`2026-10-25-fuda-refine-design.md`, 4.4 and 4.7), which wins where this
document is silent.

## 1. Intent

Refine writes `**[TBD: what is needed]**` blanks where a fact is missing
(refine design 4.4). Once a proposal is applied, those blanks sit
scattered through the task body. Nothing lists them, and nothing tells
the owner whether the task is ready to hand to an agent. Answering one
today means finding it in the textarea and editing around the marker,
and the owner has ended up writing `**[TBD: x]** → answer`, which leaves
the marker in place.

This adds a short list of the blanks still open in the task body, a way
to answer each one from that list, and a warning when an agent is
started on a task that still has open blanks.

## 2. Goals, non-goals, anti-goals

### Goals

- The task detail lists the blanks left in the body, above the
  description, so they are seen before the body is read.
- Each blank can be answered from the list. Answering replaces the
  marker in the body, so "no marker left" is the whole rule for "ready".
- Starting a task in Paseo with open blanks shows a warning in the
  start dialog. It does not block the start.
- Front end only. No API, store, or schema change.

### Non-goals

- Checking blanks in a proposal card before Apply. The card already
  highlights them, and readiness is about the task, not the proposal.
- Marking a blank as resolved without changing the text.
- Showing open blanks in the task list rows or filtering by them.
- Recognizing the `→ answer` form written so far as answered. Those
  tasks keep showing the blank until it is answered from the list or
  the marker is edited away.

### Anti-goals

- A server-side "ready" flag. This is a reading aid, not a record, so a
  value that could drift from the body is not stored.

### How the owner uses it

Some questions have no answer before the work starts, for example "which of
the two layouts, after seeing the screenshots". They are listed apart from the
questions to answer first (3.5).

1. Open the refined task. "Open questions (N)" above the description holds
   what to answer before the work starts. Answer those as usual.
2. "Ask during work (N)" below it holds what the agent asks later. Nothing has
   to be done there. Answering early is possible with the same input, and the
   agent then does not ask.
3. Press "Mark reviewed". It is available once "Open questions" is empty,
   whatever "Ask during work" still holds, and moves a Backlog task to Todo as
   always. Start the agent, or let the automatic start pick the task up.
4. The agent works up to the point where it can show something, asks with the
   material (screenshots, a comparison), and waits. Answer in the Agent tab.
   It writes the answer into the description, and the row goes away.
5. A merged task with such a question left is not closed on its own. Answer
   the row, or remove the marker, and close the task.

## 3. Decisions

### 3.1 What counts as a blank

The same rule the proposal card uses: strong text whose own text starts
with `[` and ends with `]`. The body is parsed as Markdown (with
`mdast-util-from-markdown`, already in the bundle through
`react-markdown`), so markers inside code spans and code blocks, as in
a task that describes the marker format itself, are not blanks.

Blanks inside the `Original text` fold (refine design 4.4, Apply) are
not listed. A body refined twice keeps the first proposal there, and
its blanks were answered or dropped by the second one.

### 3.2 Label and answer form

The text inside the brackets is the label. When it contains a colon
(`:` or `：`), the part after the first colon is the label, so
`**[TBD: target version]**` and `**[要確認: 対象バージョン]**` show as
"target version" and "対象バージョン". Without a colon the whole text is
the label. A colon inside a code span does not count.

The label keeps the Markdown source of the marker, so inline code such
as `` `--ok` `` survives in the list and in the answered line. The list
shows code spans as code.

Answering replaces exactly that marker (by its position in the body,
so two markers with the same text stay apart) with
`**<label>:** <answer>`. The answer is one line, trimmed. An empty
answer cannot be submitted.

A label that carries the recommendation mark refine adds after the
recommended option (`（推奨）`, `(推奨)` or `(recommended)`, case
insensitive) also gets an "Accept" button after "Answer". The mark may
include an explanation after punctuation or whitespace, such as
`（推奨。移行が不要）` or `(recommended, no migration)`. It answers
with a fixed line in the mark's language, "推奨案で" or "As
recommended", through the same path as "Answer". The label already
names the option, so the line reads unambiguously, and nothing has to
guess where the option's name starts. Rows without the mark have no
button. It sits in the input row, as the third button, so the wrapped
row keeps the label on its own line.

### 3.3 Where it shows

Inside the Description section, above its header row, so it moves with
the body and works on the text being edited:

- Hidden when the body has no blank.
- Otherwise a bordered box titled "Open questions (N)" with the hint
  "Answer these before starting work." and one row per blank: the label
  and a one-line input with an "Answer" button (Enter submits) and, for
  a recommended label, "Accept" (3.2).
- The list follows the textarea text, not the saved body, so it reacts
  to typing and an answer goes through the normal autosave. An answer
  replaces the marker in the current text, so an unsaved edit is kept.
- After the last blank is answered in this view, the box stays with
  "All open questions are answered." until the detail is left. Its
  border and title then switch from the warning color to the success
  color, since nothing is left to act on.

### 3.4 Start in Paseo

The start dialog counts the blanks in the task's saved body (the list
rows carry the body too, so Shift+S from the list works the same) and,
when there are any, shows "N open questions remain in the description."
above the actions. `startBlockReason` is unchanged.

### 3.5 Questions to ask during the work

A question that only the finished or half-finished work can answer is written
with its own marker:

- `**[Ask during work: which layout, after seeing the screenshots]**`
- `**[実行中に確認: スクリーンショットを見て、どちらの配置にするか]**`

The text before the first colon decides the kind. It has to be one of these two
phrases (case and surrounding spaces do not matter). The Japanese one is for
Japanese text and the English one for every other language. Unlike `TBD`, the
phrase is never translated: every blank with another prefix, or none, is an
open question, so a free translation would silently block Mark reviewed again.
The same rule lives in `web/src/features/refine/blanks.ts` and
`internal/refine/blanks.go`.

Label, answer form, "Accept" and "Ask" are those of 3.2. What differs:

| Place | Open question | Ask during work |
| --- | --- | --- |
| Task detail | "Open questions (N)", warning color | "Ask during work (N)", neutral color, below it |
| Mark reviewed | disabled while one is left | not affected |
| Start dialog | counted in the warning | not counted |
| Automatic start | not looked at | not looked at: the agent works up to the question and waits |
| Automatic close after the merge | kept open | kept open, with its own reason |
| Label check of refine and agent writes | checked | checked, and the marker is kept |
| Analysis of past blanks | counted | left out: asking is intended, and an earlier answer does not predict the next one |

The agent prepares the material, asks the owner, does not settle the point
itself, and then replaces the marker with `**<label>:** <answer>`. Refine uses
the marker only when the answer needs a result of the work. It keeps an
unanswered one on the next run. An older server, runner or page reads the
marker as an open question, which is the safe side.

Rejected: a button that defers a question (the owner would have to press it
every time, and the deferral needs its own record), and a plain step in the
body (nothing counts it, and the task could be closed without the answer).

## 4. Left to the builder

- Visual styling, reusing the warning color token (the success color
  token once every blank is answered).
- Module layout within `web/src/features`.
