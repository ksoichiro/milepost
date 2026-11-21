# fuda Ask without a repository implementation plan

Spec: `docs/superpowers/specs/2026-11-21-fuda-repoless-chat-design.md`.
One branch, test first in each task.

- [x] 1. Spec and plan. Notes in the project chat, inbox and undertakings
  designs that point here.
- [x] 2. Manager: `Config.ChatDir`, the root of the empty working
  directories (`<data dir>/ask-chat`). `StartChat`, `resumeLocked` and
  `hostInfo` use `<ChatDir>/<project ID>` when the project has no
  `repo_path`. No fetch for a task chat without a repository. Tests for start,
  resume and the host info of such a chat.
- [x] 3. Instructions: `chat_prompt.tmpl` branches on the missing repository
  (spec 3.3). Prompt tests for both.
- [x] 4. Store: automatic sort and sign-in retries skip a task with an open
  chat about it (spec 3.5). A move takes the task's chats along (spec 3.6).
  Store tests.
- [x] 5. Web: the form is enabled without a repository and shows the
  no-repository hint; the Ask tab banner follows (spec 3.4). Component tests.
- [x] 6. README: Ask, inbox sorting and Undertakings sections.
