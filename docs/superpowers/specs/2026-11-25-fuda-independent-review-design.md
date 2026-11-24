# Independent review of task changes

The owner can ask a separate agent to challenge an implementation from the Agent tab. The review is started only on request and does not affect automatic merging or task status.

## Approach

Start a task-scoped Ask chat with an editable, server-generated review prompt. A chat can run alongside the implementation session and uses the existing restrictions on file writes. A second task session would need changes to the single-live-session rule and merge behavior. The owner selected the chat approach.

The prompt identifies the task, branch, base commit and worktree. It asks the reviewer to inspect committed and uncommitted changes, challenge claims, check the specification and project rules, and report findings with severity, location and verification steps. It requests a merge recommendation and a task comment. The project language applies, falling back to the server language.

The Agent toolbar and command palette open a dialog with the prompt and the same backend, model and effort choices remembered by Ask. Starting the review opens its conversation in the task's Ask tab. The dialog explains the Codex chat command restriction. Finished sessions and unavailable agents do not offer the action.

The prompt is fixed and is not configurable per project. Reviews are not automatic and do not gate merging.
