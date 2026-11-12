# Launch template: English default, server-wide value, reset

## 1. Problem

The first prompt of an agent session (the Launch template) defaulted to the
Japanese sentence `{id} をやって`, defined twice (web and Go). Only a project
could change it, automatic starts had a separate Prompt field that ignored it,
and nothing offered a way back to the default.

## 2. Decisions

- The built-in default is English: `Work on {id}. Reply in {language}.` It is
  defined once, in `model.DefaultLaunchTemplate`, and the web reads it from
  `GET /api/v1/settings` as `launch_template_default`.
- New placeholder `{language}`. The owner chose to keep the language
  instruction inside the editable template (a project may want a different
  place or wording) instead of an invisible system prompt line. Its value is
  the project's `refine_language`, else the server's `refine.language`, the
  same setting chat and the MCP instructions use. Renaming that setting is out
  of scope.
- The template resolves in this order: the project's `launch_template`, the
  server-wide `launch_template`, the built-in text. Empty means "use the next".
- Server-wide value: `settings` key `agent_launch_template`, read and written
  as `launch_template` in `GET`/`PATCH /api/v1/settings` (up to 4000 bytes,
  trimmed, empty deletes the row). It is edited in Preferences, Server.
- Automatic starts use the same resolution. The Prompt field of
  `agent_auto_start` is removed. Migration 00040 moves a Prompt that differs
  from the old built-in text into `agent_launch_template` and drops the key
  from the JSON.
- "Reset to default" buttons sit next to the project field and the
  server-wide field. They save an empty value. Each field's placeholder and
  preview show the text that applies when it is empty.
- No CLI command changes the server-wide value: no command for server settings
  exists yet, and `PATCH /api/v1/settings` covers it. `fuda project update
  --launch-template` already exists.
- Export and import carry projects' `launch_template` already. The server-wide
  value lives in `settings`, which they do not carry.

## 3. Out of scope

- The internal system prompts (`ask_prompt.txt`, `chat_prompt.tmpl`).
- The default of `refine.language` (`Japanese`) for open source use. Done later: the server-wide key is now the top-level `language` (`FUDA_LANGUAGE`, default `English`), and `refine.language` is a deprecated fallback.

## 4. Work kinds

The agent instructions of the task's work kinds follow the rendered template
(`2026-11-13-fuda-work-kinds-design.md`). The template itself is unchanged.
