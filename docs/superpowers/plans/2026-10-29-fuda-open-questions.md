# Open Questions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** List the refine blanks left in a task body above the description, answer them from that list, and warn in the Paseo start dialog while any remain.

**Architecture:** Front end only. A pure module parses the body with `mdast-util-from-markdown`, skips the `Original text` fold, and returns each blank with its offsets. `TaskBody` renders an `OpenQuestions` box over its own text state, so answers go through autosave. `StartPaseoDialog` counts the blanks of the saved body.

**Tech Stack:** React 19, Vitest + Testing Library.

**Spec:** `docs/superpowers/specs/2026-10-29-fuda-open-questions-design.md`

## Global Constraints

- Blank: strong node whose direct text starts with `[` and ends with `]`, outside code and outside the `Original text` fold.
- Label: text after the first `:` or `：` (trimmed), else the whole inner text.
- Answer replaces the marker at its offsets with `**<label>:** <answer>`. Answer is trimmed and single-line, empty is refused.
- Strings (exact): `Open questions (N)`, `Answer these before starting work.`, `Answer`, `All open questions are answered.`, `N open question(s) remain in the description.`
- No API or Go change. Never write fuda task IDs into the repository.

---

### Task 1: Blank parser

**Files:**
- Create: `web/src/features/refine/blanks.ts`, `web/src/features/refine/blanks.test.ts`
- Modify: `web/package.json`, `web/pnpm-lock.yaml` (direct dependency on `mdast-util-from-markdown`, same version as the lockfile already resolves)

**Interfaces:**
- Produces: `type Blank = { label: string; start: number; end: number }`, `findBlanks(body: string): Blank[]`, `answerBlank(body: string, blank: Blank, answer: string): string`.

- [x] **Step 1: Write the failing tests**: labels with `:`, `：` and none, code span and code block ignored, `Original text` fold ignored, two equal markers answered independently, plain strong text ignored.
- [x] **Step 2: Run, see them fail**: `pnpm --dir web exec vitest run src/features/refine/blanks.test.ts`
- [x] **Step 3: Implement**
- [x] **Step 4: Run, see them pass**

### Task 2: Open questions box in the description

**Files:**
- Create: `web/src/features/task-detail/OpenQuestions.tsx`, `web/src/features/task-detail/OpenQuestions.module.css`
- Modify: `web/src/features/task-detail/TaskBody.tsx`, `web/src/features/task-detail/TaskBody.test.tsx`

- [x] **Step 1: Write the failing tests** in `TaskBody.test.tsx`: no box without blanks, box lists labels, answering replaces the marker and autosaves, last answer shows the done message.
- [x] **Step 2: Run, see them fail**
- [x] **Step 3: Implement**
- [x] **Step 4: Run, see them pass**

### Task 3: Warning in the Paseo start dialog

**Files:**
- Modify: `web/src/features/paseo/StartPaseoDialog.tsx`, `web/src/features/paseo/StartPaseoDialog.module.css`, `web/src/features/paseo/StartPaseoDialog.test.tsx`, `web/src/features/paseo/usePaseoStart.tsx`

- [x] **Step 1: Write the failing test**: a task body with two blanks shows the warning and Start stays enabled.
- [x] **Step 2: Run, see it fail**
- [x] **Step 3: Implement**: the dialog's `task` prop gains `body: string | null`, `usePaseoStart` passes it.
- [x] **Step 4: Run, see it pass**, then `make ci`.
