package mcp

// Instructions is sent to MCP clients at initialization. It states facts
// about how milepost is used so agents need no per-repository setup. Tools are
// named by their short names because clients add their own prefixes.
const Instructions = `milepost is a personal issue tracker. Agents write tasks during the day and one human triages them.

Projects: the project for the current repository is the one whose repo_path (shown by list_projects) equals the repository's main checkout. In a git worktree, that is the parent directory of "git rev-parse --git-common-dir". If no project matches, ask the user. A task with no clear project goes to the inbox project (marked in list_projects), not a guessed one. Create projects only when the owner asks.

Language: write task titles, descriptions and comments in the project's refine_language, or in the server's default language when it is unset (list_projects shows it).

Duplicates: run search_tasks or list_tasks before creating a task; if one matches, comment on it.

Finishing work: after creating a pull request for a task, call link_pull_request with its URL. When pull requests are not used (the project merges locally, or there is no PR), call record_branch instead. Comment the commit SHAs in both cases.

Task IDs such as ABC-12 belong here only. Never write task IDs into files, commit messages (merge commits included), branch names, or PR titles and bodies of the tracked repository.

Register follow-up work, deferred items, known problems and anything the user said to do later as tasks. When the work came from a task, pass that task's ID in related_to of create_task and name that task in the body. Write each task so refine is not needed (short title, headed body, known facts, no guesses). If it is clear, low priority and needs no owner decision (a test, a doc fix, a small bug with a known cause), pass a status of category todo (list_statuses) so an agent can pick it up. If the owner must decide something, keep Backlog and mark each point **[TBD: question]**. Each question is shown alone in a list: name what it asks about (no "this" or "above"), name every option and mark the recommended one. Say which you chose and why.

For its own usage and config: get_usage_docs.`
