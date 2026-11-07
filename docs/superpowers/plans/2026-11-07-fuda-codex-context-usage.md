# fuda Codex context usage Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let a Codex agent session report its current context percentage in the Agent tab.

**Architecture:** The Codex app-server's `thread/tokenUsage/updated` notification supplies cumulative token usage and an optional model context window. The translator will convert that data into the existing Claude-compatible `assistant.message.usage` and `result.modelUsage` fields, so the browser's existing context meter needs no backend-specific branch.

**Tech Stack:** Go 1.26, React 19, TypeScript, Vitest.

**Spec:** `docs/superpowers/specs/2026-11-04-fuda-codex-backend-design.md`, `docs/superpowers/specs/2026-11-01-fuda-agent-usage-design.md`

## Global Constraints

- Do not use a model-specific fixed context-window value.
- When Codex omits `modelContextWindow`, retain the existing unknown (`Ctx —`) behavior.
- Preserve Claude Code context-meter behavior and Codex plan-usage events.
- Do not put fuda task IDs in repository files, commits, branches, or PR text.

## Review Focus

- Ignore token notifications for a different thread.
- Use the last call's (`last`) usage rather than the cumulative (`total`) usage. The meter shows the current context size, and the thread total grows past the window.
- Treat a missing or zero context window as unavailable rather than inventing one.
- Emit the Codex model name on both translated usage records so the browser selects the matching window.
- Preserve the existing unknown-notification behavior for malformed token payloads.

### Task 1: Translate Codex token usage

**Files:**
- Modify: `internal/agent/codex/translate.go`
- Test: `internal/agent/codex/translate_test.go`

- [x] Add a failing translation test for a real-shaped `thread/tokenUsage/updated` notification. It must assert cumulative input, cache-write, and cached-input token mapping, the model name, and its context window.
- [x] Run `go test ./internal/agent/codex -run TokenUsage -race` and verify the test fails because the notification is ignored.
- [x] Translate valid current-thread token usage into an `assistant` event with `message.usage` and a `result` event with `modelUsage.<model>.contextWindow`; emit no context window when it is absent or invalid.
- [x] Run `go test ./internal/agent/codex -run TokenUsage -race` and verify it passes.

### Task 2: Prove browser compatibility

**Files:**
- Modify: `web/src/features/agent/usage.test.ts`

- [x] Add a Codex-shaped translated event pair that yields a percentage through `contextUsage`.
- [x] Run `pnpm --dir web exec vitest run src/features/agent/usage.test.ts --reporter=verbose --pool=threads --maxWorkers=1` and verify it passes without changing `usage.ts`.

### Task 3: Verify and integrate

- [x] Run focused Go and web tests, then `make ci` and `make web-e2e`.
- [x] Review `git diff HEAD`, commit the focused change, push the branch, create a pull request, and link it to the task.
