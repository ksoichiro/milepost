# fuda undertakings implementation plan

Spec: `docs/superpowers/specs/2026-11-19-fuda-undertakings-design.md`.
One branch, test first in each task.

- [ ] 1. Spec and plan.
- [ ] 2. Summary, store: migration `00055_task_summary.sql` adds
  `tasks.summary TEXT NOT NULL DEFAULT ''`. `model.Task.Summary`,
  `CreateTaskInput.Summary`, `UpdateTaskInput.Summary` (`*string`, empty
  clears). Validation (trim, no line break, at most 200 characters, else
  `ErrInvalid`), activity row `summary`, full-text search, export and
  restore. Tests in `internal/store`.
- [ ] 3. Summary, API, CLI and MCP: the inputs reach the handlers through the
  model. CLI `--summary` and `--no-summary` on `task create` and
  `task update`. MCP `create_task` and `update_task` take `summary`.
  Regenerate `web/openapi.json` and the web schema. Tests in
  `internal/server`, `internal/cli`, `internal/mcp`.
- [ ] 4. Summary, Web: a one-line Summary field under the title in the task
  detail, autosaved like the title. The map rows show the summary after the
  title. Component tests.
- [ ] 5. Ask chat over a map: `ChatSystemPrompt` takes the map lines and
  renders them with the new rules (spec 4.1 and 4.2). The manager reads the
  descendants on every start and resume. Tests for the prompt, the cut at
  200 lines and the manager wiring.
- [ ] 6. Ask chat, repositories of the map: `AgentHostInfo.AddDirs`, filled
  by the manager for a chat about a task (spec 4.3). The Claude host passes
  `--add-dir` for each. Tests for the collection (other projects only,
  existing directories only) and the host arguments.
- [ ] 7. README "Undertakings" section (spec 5). An e2e flow for the summary
  on the map.
