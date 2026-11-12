# Help chat: asking about fuda itself

A chat that answers questions about installing, configuring and using fuda,
without a project. It extends the project chat
([design](2026-11-02-fuda-project-chat-design.md)) and builds on the embedded
documents of the `get_usage_docs` tool.

## Decisions

- **Same chat infrastructure, no project.** A help chat is an `agent_sessions`
  row with `kind = 'chat'` and `project_id NULL`. The chat page, streaming,
  resume of a stopped chat, rename, mark done, delete and the usage meter all
  work unchanged because they key on the session ID. Migration 00053 makes
  `project_id` nullable by rebuilding the table, the way migration 00021 did.
- **Reached outside projects.** The web route is `/help` (list, new-chat form)
  and `/help/$sessionId`. Entry points are a link in the Help section of
  Preferences and the command palette item "Ask about fuda" (`scoped: false`),
  so both desktop and the phone PWA reach it. The project's Ask screens never
  list or open it: `ListAgentChats` filters on `project_id = ?`.
- **API.** `POST /api/v1/help-chats` starts one and `GET /api/v1/help-chats`
  lists them. Everything after the start uses the existing
  `/api/v1/agent-sessions/{sid}` endpoints. The first message takes no task and
  no images, because pending images are stored per project. Follow-up messages
  can still carry images.
- **Working directory.** `<data dir>/help-chat`, created empty with mode 0700
  when a help chat starts or resumes. The directory is never a project's
  repository. It confines nothing by itself, so the tools below do the
  restricting.
- **Tools.** Claude Code runs the chat with the embedded plugin injected, so
  the fuda server has a known name. `--allowedTools` holds only
  `get_usage_docs`. `--disallowedTools` holds the file editing tools, `Bash`
  and every other fuda tool, each under both server names
  (`mcp__plugin_fuda_fuda__*` and `mcp__fuda__*`). Denying by name is needed
  because Claude Code asks the owner about a tool that is neither allowed nor
  denied, and a help chat must show no approval card. `host.AllFudaTools` lists
  every tool, and a test in `internal/mcp` fails when the server gains a tool
  the list lacks. Codex runs in its read-only sandbox with `enabled_tools`
  limited to `get_usage_docs` (`AgentHostInfo.FudaTools`).
- **Prompt.** `help_prompt.tmpl`, separate from the project chat prompt. It
  tells the agent to answer from `get_usage_docs`, to name the document it used,
  and not to guess when the documents do not cover a question. Replies use the
  server's default language.
- **Backend and model.** The `[agent]` settings, as for Ask. A dedicated setting
  can be added when someone needs one.
- **Not in the attention list.** Needs-you counts and push notifications are
  built from sessions joined to a project, so a help chat adds no badge or
  notification. It asks the owner nothing, so this loses nothing.

## Not done

- A read-only help page that shows the documents without asking.
- Images with the first message.
