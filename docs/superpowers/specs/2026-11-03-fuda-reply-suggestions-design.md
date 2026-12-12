# Reply suggestions

Design for answering an agent's plain-text question with one tap. It extends
agent sessions (`2026-10-31-fuda-agent-sessions-design.md`, sections 4.5 and
4.8) and project chats (`2026-11-02-fuda-project-chat-design.md`). Where they
differ, this document wins.

## 1. Intent

An agent that needs a decision ends its turn in one of two ways: it calls
`AskUserQuestion`, which the Agent tab shows as a card with buttons, or it
writes the question as plain text ("How do we proceed? 1. ... 2. ...") and
waits. The second way gives the owner nothing to tap. They type "1" or a
sentence into the message box, on a phone more often than not.

Goals:

- Make agents ask with `AskUserQuestion` more often, by telling them to.
- When an agent still asks in plain text, show the options it listed as
  buttons, so the owner answers with a tap.
- Questions with several topics get one choice per topic and one send.
- Typing in the message box keeps working for everything else.

Non-goals:

- Generating suggestions with a model. Decided against for now, see 2.3.
- Suggestions for questions that list no options (open questions).
- Buttons on turns that ended before this shipped. Only the newest turn of a
  session waiting for the owner gets them.
- Changing `QuestionCard`.
- Forcing `AskUserQuestion` by denying other ways to ask. An agent cannot be
  stopped from writing a question.

Anti-goal: a wrong button is worse than none. A button that sends something the
owner did not mean, or that appears on a turn that asked nothing, costs more
than the typing it saves. When the extraction is unsure, show nothing.

## 2. Decisions

Settled by the owner on the task:

- Do both: tell agents to use `AskUserQuestion`, and show buttons for the plain
  text that remains. They can ship in stages.
- The instruction belongs in what fuda gives claude itself (the appended system
  prompt), not in a repository's CLAUDE.md, which would leave it to each
  repository.
- Multi-topic questions get buttons per topic.
- Few operations: a tap sends at once. With several topics, the owner picks one
  option per topic and presses a send button.
- Whether to call a model for suggestions was left to the data. The owner asked
  for an analysis of past conversations first.

### 2.1 What the past conversations show

The analysis is on the task (comment "過去データの分析結果"). Over 476 turns of
75 task sessions, `AskUserQuestion` ended 11 turns. Of the 273 turns followed by
a real owner message, 107 ended with a numbered list and a question, and in 58%
of those the reply was only a number or "yes" ("1" in 51 of 62). Turns that
asked without listing options (42) were answered with a bare number or "yes" 5
times. The figures are rough: the classification was a simple rule checked by
eye on 14 turns.

### 2.2 Builder's calls (not agreed with the owner)

- The instruction goes to task sessions and to chats, since a chat asks the
  same kind of questions.
- A tap sends the option as text, not only its number, so the transcript reads
  on its own. Format in 3.2.
- Extraction runs in the browser on the events already loaded. No server change
  for stage 2, no new stored data.
- The text searched is the last non-empty text block of the last assistant
  event (not from a subagent) before the newest `result`, the same text the
  analysis in 2.1 classified. It is one event, so it is complete even when the
  stream was opened from its newest events (tail load) and older events are
  not loaded. Nothing is fetched for the strip. A turn whose final message has
  no options but whose earlier message had them shows nothing.
- `AskUserQuestion` works the same in chats: `ChatDisallowedTools` removes the
  file writing tools only, and the card is rendered by the shared
  `Conversation`. A chat's changed system prompt on resume needs no guard,
  because chats already receive theirs on every start and resume.
- The sent label is the item's whole first line without Markdown emphasis
  markers, so "(recommended)" stays. It is not truncated; items over 120
  characters are not offered at all.
- The question gate also accepts the English "which", "let me know" and
  "please". An English message with a list and none of these words, and no
  question mark, shows nothing.
- Selections of a several-topic strip are component state keyed on the seq of
  the turn's `result`, so a new turn or an owner message drops them.

### 2.3 No model for suggestions

Questions without a list of options were mostly answered in free text, so
generated candidates would rarely be the answer, and each call costs money and
a wait on the turn that matters most. Revisit after stage 2 has run for a while
and the share of unanswered-by-button turns is measured again (section 5).

## 3. Design

### 3.1 Stage 1: the system prompt

`Manager.HostInfo` already sets `AppendSystemPrompt` for chats and leaves it
empty for task sessions. Both kinds now get a short instruction, appended to
the chat prompt for chats and alone for tasks:

- When you need the owner to choose or to answer, call `AskUserQuestion`
  instead of writing the question in your reply.
- Put the questions of one turn in a single call, one entry per topic, with
  your recommended option first and labelled as recommended.
- Use plain text only for a question that has no fixed set of answers.
- Before calling `AskUserQuestion`, explain in the reply text of the same turn
  what needs deciding, the findings it rests on, what each option means and
  how the options differ, and the recommendation with its reason. The card
  sums up that explanation and does not replace it.
- Give every option a one-sentence description of what its label alone does
  not say, and offer no option the reply text has not explained.

The last two rules came later: agents showed a bare card with no text before
it, and the owner had to type "explain" into Other before they could choose.
For the same reason the question card shows each option's `description` under
its label (the button or checkbox keeps the label alone as its name, so the
answer is still the label). Codex sessions, which ask in a numbered list at
the end of the final reply (`codex_task_prompt.txt`), get the same "explain
before the list" rule.

The text is a plain file (`ask_prompt.txt`, no template fields) embedded in the
agent package, with its trailing newline trimmed. It is sent on
every start and resume, so sessions already running pick it up when they next
resume. It is English, like the rest of the prompt. The reply language rule of
the chat prompt is unchanged.

### 3.2 Stage 2: buttons under the conversation

**Extraction** (`web/src/features/agent/suggestions.ts`, pure and tested). Input:
the text of the last top-level assistant text item of the newest turn
(subagent text is not used). Output: a list of topics, each with an optional
heading and two or more options (number and label), or nothing.

- A list is a run of lines that start with `1.`, `1)`, `1、` or a circled
  number, with consecutive numbers starting from 1. `.` and `)` must be
  followed by whitespace, so `1.5 seconds` is not an item. A line that
  continues an item (indented, a bullet, or a blank line inside the list)
  belongs to that item. Fenced code blocks are ignored.
- The label is the item's first line without Markdown emphasis and backticks.
  When the line starts with a `**...**` span, the span is the label (plus a
  short parenthetical right after it, such as "(推奨)") and the description
  after it is dropped.
- A new run that starts again from 1 is a new topic. Its heading is the closest
  non-list line above it, trimmed and without Markdown markers.
- Only the part of the message after its last heading line of level 1 or 2 is
  searched. When there is no such heading, only the last 1500 characters are
  searched (the cap does not apply when such a heading exists). This keeps
  lists of results earlier in a long report from being taken for options.
- Any invalid run in the searched part refuses the whole message: numbering
  that does not start at 1 or skips a number, more than 6 items, an empty label
  or one over 120 characters. A single `1.` alone is not a list. A list is
  also refused when any label ends with a question mark (a list of questions
  is not options).
- The message must also ask to choose. A choice cue (どれ, どちら, どの,
  いずれ, 選, 番号, どうし, どう進, or the English words which, choose, pick,
  prefer, option(s), word-bounded) must appear in the intro paragraph above
  the first list (blank lines skipped upward, the heading line itself not
  counted) or in the first paragraph after the last list. A question mark,
  "ください", "お知らせ", "please" or "let me know" alone is not enough, and
  "どれも" / "どちらも" are not cues. Otherwise nothing is offered.

**When shown.** Under the last turn, above the message box, only while the
session waits for the owner (state idle, no pending card) and the newest item
is that turn's end, a turn that did not fail (a turn with an error shows
nothing). Any later owner message, or a new turn, hides it. A session with an
`AskUserQuestion` card pending shows none, and a turn that called
`AskUserQuestion` shows none. Accepted cost: the stream may be loaded from its
tail, so an earlier `AskUserQuestion` of the same turn may be missing from the
loaded events and the strip may then show next to an answered question.

**One topic.** Each option is a button labelled `N. label`, the same text it
sends, so the number the agent wrote stays visible. Tapping it sends at once through the
existing message mutation (`useSendAgentMessage`) with the text `N. label`. The
buttons are disabled while that request is pending and, after a successful send,
until the next turn. A failure shows in the strip's own alert, not in the
message box's error line.

**Several topics.** Each topic is a group of options in which one can be
selected (tapping again clears it), with its heading above. A "Send" button
sends one message with a line per topic, `heading: N. label`, or `N. label` when
a topic has no heading. It is enabled when every topic has a choice. Choosing
for some topics only is done by typing.

**Typing.** The message box stays where it is and is not changed. A link-style
control "Reply in your own words" is not needed: the box is already there. The
buttons do not fill the box.

**Offline.** Buttons are disabled when the browser is offline, as Send is.

**Where.** `Conversation.tsx` renders the strip between the activity bar and the
message box for both task sessions and chats, so both get it.

## 4. Testing

Stage 1: a Go test that `HostInfo` returns the instruction for a task session
and for a chat, and that the chat's own rules are still there.

Stage 2: table tests for the extraction taken from real turns (the cases in the
analysis: a single recommended list, two topics with a heading each, a report
with a numbered list and no question, unrelated questions after a list ("Should
I open a PR?"), lists of questions, broken numbering, a list inside a long
report, nested bullets under items, circled numbers). Component tests for the
strip: one tap sends the text, several topics need every choice, it disappears
after any owner message, it is absent while a question card is pending or the
session is running. One e2e flow in `make web-e2e` against the stub claude for
the one-tap case.

## 5. Success

After deploy, run the analysis again on the new turns:

- The share of turns that end with `AskUserQuestion` rises from 11 of 476.
- Of turns that still end with a list and a question, most show the strip, and
  the strip is not shown on turns that asked nothing (checked by eye on a
  sample).

## 6. Left to the builder

- The exact wording of the instruction in 3.1.
- Regular expressions and their order in 3.2; the thresholds there (1500
  characters, 120, 6) are starting points to tune against the real turns.
- Styling of the strip, using the existing card styles.
- Whether to split the work in two pull requests (prompt, then strip). Either
  is fine.
