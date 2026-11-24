# Independent Review Implementation Plan

**Goal:** Let the owner start an independent review of a task session as an Ask chat.

**Architecture:** The server renders a fixed prompt from the task, project and session. The web dialog uses the existing chat start flow and opens the resulting conversation in Ask.

**Tech Stack:** Go, React, TypeScript, Playwright.

**Spec:** `docs/superpowers/specs/2026-11-25-fuda-independent-review-design.md`

## Work

- [x] Test prompt rendering and reject a session that does not belong to the requested task or has finished. Expose the prompt through the API and regenerate its schema.
- [x] Test and implement the toolbar dialog, saved Ask choices, Codex notice and navigation to the new chat.
- [x] Add the task-scoped command palette action and test its availability.
- [x] Add a stub-agent E2E flow alongside a live implementation session.
- [x] Run the project checks and review the complete diff.
