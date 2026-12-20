# fuda project launch: implementation plan

Spec: `docs/superpowers/specs/2026-12-20-fuda-project-launch-design.md`.

One pull request. Test first in each task.

- [x] **Task 1: `create_project` MCP tool.** In `internal/mcp/tools.go`, add the
  tool (spec section 4): create the project, Create repository with no URL,
  then turn on Refine and Agent auto start. Add it to `host.AllMilepostTools`
  and `host.ChatMilepostTools`, and change the MCP instructions. Tests in
  `internal/mcp/mcp_test.go`: the tool list, a run against a server with a repos
  directory (project has `repo_path`, both auto starts on), a run without one
  (error names the project created without a repository), a prefix in use
  (error). Update `internal/agent/host/codex_mcp_test.go` for the new list.
- [x] **Task 2: launch steps in the chat instructions.** In
  `internal/agent/chat_prompt.tmpl`, add the steps of spec section 5 to the
  subject part when the project has no repository. Tests in
  `internal/agent/chat_test.go`: present for a repoless subject chat, absent for
  a subject chat with a repository and for a plain repoless chat.
- [x] **Task 3: Ask form hint.** In `web/src/features/chat/ChatForm.tsx`, the
  task chat of a project without a repository says the agent can turn the task
  into a project. Test in `ChatForm.test.tsx`.
- [x] **Task 4: documentation.** `docs/web-ui.md` (Ask) and
  `docs/configuration.md` (Ask / Undertakings): how to launch a project from
  an idea.
