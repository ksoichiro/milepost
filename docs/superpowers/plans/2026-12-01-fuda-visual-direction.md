# Web UI Visual Direction Implementation Plan

**Goal:** Draw the task ID as a tag (札), add a priority stripe to list rows and make the status mark 12px with a check for Done, as the spec describes.

**Architecture:** A shared `TaskId` component owns the tag look. `TaskRow` gets a `data-stripe` attribute that a CSS `::before` turns into the stripe. `StatusDot` keeps one markup for the list, the children and the detail selector.

**Tech Stack:** React, CSS Modules, Vitest, Playwright (screenshots for the check).

**Spec:** `docs/superpowers/specs/2026-12-01-fuda-visual-direction-design.md`

## Work

One commit per task. Tests first.

- [x] Add `web/src/components/TaskId.tsx` (prefix and number spans, text content stays the plain ID, `size="lg"` for the detail header) with a test that the text is the plain ID. Use it for every place that shows a task's ID: list row (and Inbox, which shares it), detail header, children, related and relation suggestions, the parent and relation search picker, the command palette task hits, and the working, waiting and refine indicators. The "pull request list" in the spec shows the repository and the agent, and the branch list shows a short SHA, not task IDs, so they stay as they are. Add a test helper (`web/src/test/taskId.ts`) for tests that look an ID up by text.
- [x] Add the priority stripe to `TaskRow` (`data-stripe` for P0 to P2 only, a 3px `::before` inside the row, moved in beside the selection bar), with a test per priority.
- [x] Make `StatusDot` 12px and draw a check in Done, with a test per category.
- [ ] Update `docs/web-ui.md` (Tasks section) and check light, dark, phone and a custom font in screenshots. List each visible difference in the pull request.
