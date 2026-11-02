# Reply suggestions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Agents ask with `AskUserQuestion` more often, and when they still ask in plain text, the options they listed appear as buttons that answer with one tap.

**Architecture:** Stage 1 appends a fixed instruction to claude's system prompt for task sessions and chats (`Manager.HostInfo`). Stage 2 is browser only: a pure extractor reads the final text of the newest turn from the timeline items, and a strip above the message box sends the chosen option(s) through the existing message mutation.

**Tech Stack:** Go (internal/agent), React 19 + TypeScript + Vitest + Playwright (web/).

**Spec:** `docs/superpowers/specs/2026-11-03-fuda-reply-suggestions-design.md`

## Global Constraints

- Test first: write the test, see it fail, implement, see it pass, commit. One commit per task.
- Commits: English, Conventional Commits, ending with `Co-Authored-By: Claude Sonnet 5.5 <noreply@anthropic.com>`. Commits are GPG-signed: run `git commit` with `dangerouslyDisableSandbox: true` inside the Bash sandbox, never `--no-gpg-sign`.
- Never write fuda task IDs into code, comments, docs or commit messages.
- Comments explain why. Files end with a newline. Identifiers and comments in English.
- Thresholds from the spec (starting points): search the last 1500 characters when the text has no level 2+ heading; an item over 120 characters or a list over 6 items is not offered.
- Sent text: `N. label` for one topic; `heading: N. label` per line for several topics (`N. label` alone for a topic without heading). The label is the item's whole first line without Markdown emphasis markers.
- Run `make ci` and quote its result before saying a task is done.

## Review Focus

- A long report whose middle holds a numbered list of results and whose end asks nothing: no strip.
- A turn that called `AskUserQuestion` (answered or pending): no strip.
- Nested bullets or continuation lines under a numbered item: the label is the first line only.
- A list that does not start at 1, or whose numbers skip: not an option list.
- A strip left over after the owner replied, or after the session started running again: it must disappear.

---

### Task 1: Ask instruction in the system prompt (spec 3.1)

**Files:**
- Create: `internal/agent/ask_prompt.txt` (embedded text)
- Modify: `internal/agent/chat.go` (embed and expose `AskInstruction`), `internal/agent/manager.go:182-205` (`HostInfo`), `internal/model/agent.go:173` (field doc), `internal/agent/chat_test.go` or a new `internal/agent/ask_prompt_test.go`
- Regenerate: the OpenAPI document and `web/src/api/schema.d.ts` if the field doc is part of them (`make ci` runs `openapi-check`; follow its instructions)

**Interfaces:**
- Produces: `agent.AskInstruction string` (package variable, embedded). `HostInfo` returns `AppendSystemPrompt == AskInstruction` for a task session and `ChatSystemPrompt(...) + "\n\n" + AskInstruction` for a chat. `DisallowedTools` for chats is unchanged.

- [ ] **Step 1: Write the failing tests** in the style of the existing `HostInfo`/`TestChatSystemPrompt` tests: `TestHostInfoTaskSessionAsksWithAskUserQuestion` (task session: the prompt contains `AskUserQuestion`, and contains no chat rule such as "Do not implement anything"), `TestHostInfoChatKeepsRulesAndAsksWithAskUserQuestion` (chat: the prompt still contains the chat rules and ends with `AskInstruction`; `DisallowedTools` equals `ChatDisallowedTools`).
- [ ] **Step 2: Run** `go test ./internal/agent/ -run 'TestHostInfo' -v`. Expected: FAIL.
- [ ] **Step 3: Write `ask_prompt.txt`**: three short rules from spec 3.1 (ask the owner with `AskUserQuestion` rather than in the reply; one call per turn with one entry per topic, recommended option first and labelled as recommended; plain text only for questions with no fixed set of answers). English. Embed it with `//go:embed` next to `chatPromptTmpl` in `chat.go`.
- [ ] **Step 4: Change `HostInfo`** so a non-chat session sets `info.AppendSystemPrompt = AskInstruction` before returning, and a chat appends it after `ChatSystemPrompt`. Update the field doc at `internal/model/agent.go:173` (it says the text is empty for a task session) and regenerate what `make ci`'s `openapi-check` asks for.
- [ ] **Step 5: Run** `go test -race ./internal/agent/... ./internal/server/...`. Expected: PASS (other tests that asserted an empty prompt for tasks are updated, not weakened).
- [ ] **Step 6: Commit** `feat(agent): tell agents to ask with AskUserQuestion`.

### Task 2: Extractor (spec 3.2 "Extraction", "When shown")

**Files:**
- Create: `web/src/features/agent/suggestions.ts`, `web/src/features/agent/suggestions.test.ts`

**Interfaces:**
- Consumes: `TimelineItem` from `./timeline` (kinds `owner`, `text`, `tool`, `card`, `turn`).
- Produces:
  - `type SuggestionOption = { number: number; label: string }`
  - `type SuggestionTopic = { heading?: string; options: SuggestionOption[] }`
  - `extractSuggestions(text: string): SuggestionTopic[]` (empty when nothing should be offered)
  - `suggestionSource(items: TimelineItem[], sessionState: string): { resultSeq: number; text: string } | undefined`
  - `replyText(topics: SuggestionTopic[], picks: (number | undefined)[]): string` (one pick per topic, the chosen option's `number`)

- [ ] **Step 1: Write failing tests** (`suggestions.test.ts`), table-driven, with inline texts taken from real turns (Japanese and English):
  - `extractSuggestions` returns one topic with options 1..3 for a message of three numbered items ending in "どれにしますか。" (labels exclude `**` markers; "(推奨)" stays).
  - circled numbers and `1)`/`1、` markers are recognised.
  - two lists each restarting at 1, with a heading line above each, give two topics with those headings (markers stripped).
  - continuation lines and nested bullets under an item do not change its label.
  - a numbered list in a long report with no question afterwards gives `[]`; an English list with "Which do you prefer?" gives a topic; an English list with no `?` and none of "which", "let me know", "please" gives `[]`.
  - a list not starting at 1, a list with 7 items, and an item over 120 characters give `[]`.
  - a list before the last level 2 heading is ignored.
  - `suggestionSource`: returns the last top-level `text` item of the newest turn when the last item is a non-error `turn`, state is `idle` and no card is pending; returns `undefined` when state is `running`, when an `owner` item follows the turn, when the turn contains a `card` or `tool` named `AskUserQuestion`, or when a pending card exists.
  - `replyText`: one topic gives `2. Blue`; two topics give two lines `heading: N. label`, and `N. label` for a topic without heading.
- [ ] **Step 2: Run** `pnpm --dir web test -- suggestions` (use the project's vitest command). Expected: FAIL (module missing).
- [ ] **Step 3: Implement** the four exports. Approach: parse line by line into runs of consecutive numbered items starting at 1; the question gate looks at the paragraph before the first list of the final group and the text after the last list, using `？`, `?`, `どれ`, `どちら`, `ください`, `お知らせ`, `which`, `let me know`, `please` (case-insensitive).
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): extract reply suggestions from an agent's last message`.

### Task 3: The strip in the conversation (spec 3.2 "One topic", "Several topics", "Offline", "Where")

**Files:**
- Create: `web/src/features/agent/ReplySuggestions.tsx`, `web/src/features/agent/ReplySuggestions.module.css`, `web/src/features/agent/ReplySuggestions.test.tsx`
- Modify: `web/src/features/agent/Conversation.tsx` (render between `ActivityBar` and `MessageBox`, only when `unavailable` is undefined)

**Interfaces:**
- Consumes: `extractSuggestions`, `suggestionSource`, `replyText` (Task 2); `useSendAgentMessage(sessionId)` from `../../api/mutations` (`mutateAsync({ text, imageIds: [] })`); `useOnline`/`isOnline` from `../../lib/online`.
- Produces: `ReplySuggestions({ sessionId, items, sessionState }: { sessionId: string; items: TimelineItem[]; sessionState: string }): JSX.Element | null`.

- [ ] **Step 1: Write failing component tests**, following `QuestionCard.test.tsx` and `MessageBox.test.tsx` for setup:
  - one topic: tapping "Blue" posts `{ text: "2. Blue" }` to `/api/v1/agent-sessions/{sid}/messages` at once.
  - two topics: tapping one option per topic does not send; the Send button is disabled until both are chosen, then posts the two-line text; tapping a chosen option again clears it.
  - renders nothing while the session state is `running`, after an owner item, with a pending `AskUserQuestion` card, and when offline buttons are disabled.
  - selections reset when a new turn's `resultSeq` arrives (rerender with new items).
  - a failed send shows the error text from the mutation (`role="alert"`) and keeps the choices.
- [ ] **Step 2: Run** `pnpm --dir web test -- ReplySuggestions`. Expected: FAIL.
- [ ] **Step 3: Implement `ReplySuggestions`** with local state keyed on `resultSeq`, styles from the existing card styles (`PromptCard.module.css`) where they fit. Render it in `Conversation.tsx` with `items`, `state` and `initial.id`.
- [ ] **Step 4: Run** `pnpm --dir web test` and `pnpm --dir web lint`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): answer an agent's listed options with one tap`.

### Task 4: End to end, documentation and final check

**Files:**
- Modify: `internal/agent/stubclaude/stub.go` (a `STUB-CHOICES` trigger next to `STUB-ASK` that ends a turn with a numbered list and a question as plain text), `internal/agent/stubclaude/stub_test.go`, `web/e2e/agent.spec.ts` (new flow), `AGENTS.md` (one status paragraph in the style of the others, pointing at the spec and this plan)

- [ ] **Step 1: Write the failing stub test** that `STUB-CHOICES` produces an assistant text with "1. " and "2. " items and a question, and then a result (follow the `STUB-ASK` test).
- [ ] **Step 2: Run** `go test ./internal/agent/stubclaude/ -v`. Expected: FAIL; implement the trigger; run again, PASS.
- [ ] **Step 3: Write the e2e flow** `reply suggestions answer a plain-text question with one tap` in `agent.spec.ts`: start an agent with a prompt containing `STUB-CHOICES`, wait for the turn to end, tap the first button, and expect the owner message `1. ...` in the conversation and the strip gone.
- [ ] **Step 4: Run** `make web-e2e`. Expected: PASS.
- [ ] **Step 5: Add the AGENTS.md paragraph, then run `make ci`** and quote its result.
- [ ] **Step 6: Commit** `test(web): cover reply suggestions end to end` (include the AGENTS.md change).

---

## Self-review

- Spec coverage: 3.1 → Task 1; extraction, when shown, one topic, several topics, offline, where → Tasks 2 and 3; testing section → tests in each task plus Task 4; success measurement (section 5) is a post-deploy analysis, not code.
- Not covered by design: re-running the data analysis after deploy (spec 5). Register it as a fuda task when the work merges.
