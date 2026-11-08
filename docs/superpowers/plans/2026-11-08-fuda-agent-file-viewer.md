# fuda agent file viewer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Read a file of a session's worktree inside fuda.

**Spec:** `docs/superpowers/specs/2026-11-08-fuda-agent-file-viewer-design.md`

**Tech Stack:** Go, Huma, React 19, TypeScript, Vitest.

## Global Constraints

- Read only. Never read outside the worktree, links included.
- Do not put fuda task IDs in repository files, commits, branches, or PR text.

## Review Focus

- Path checks happen on the resolved path, after `EvalSymlinks`.
- A deleted file and a finished session are not linked or opened.

## Tasks

- [x] `internal/agent/files.go`: `Manager.ReadFile` with path checks, size and binary limits (`files_test.go`).
- [x] `GET /api/v1/agent-sessions/{sid}/file` (`api_agent_test.go`), regenerate `web/openapi.json` and `schema.d.ts`.
- [x] Web: `useAgentFile`, `FileTab`, `?tab=file&file=` in the task list search, tab wiring in `TaskDetail`.
- [x] Web: links from the Changes popover, tool call rows and assistant text (`filePaths`, `remarkFileLinks`, `AgentMarkdown`).
- [x] Update "Later stages" in the sessions design.
