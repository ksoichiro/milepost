package mcp

// Instructions is sent to MCP clients at initialization. It states facts
// about how fuda is used so agents need no per-repository setup. Tools are
// named by their short names because clients add their own prefixes.
const Instructions = `fuda is a personal issue tracker. Agents write tasks during the day and one human triages them.

Projects: each project has a prefix and may have a repo_path. The project for the current repository is the one whose repo_path equals the repository's main checkout. In a git worktree, the main checkout is the parent directory of the output of "git rev-parse --git-common-dir". list_projects shows each repo_path. If no project matches, ask the user. Do not create a project unasked.

Language: write task titles, descriptions and comments in the project's refine_language, or in the server's default language when it is unset. list_projects shows the language to use for each project.

Duplicates: run search_tasks or list_tasks before creating a task. If a matching task exists, add a comment instead of creating another.

Finishing work: after creating a pull request for a task, call link_pull_request with its URL. When pull requests are not used (the project merges locally, or there is no PR), call record_branch instead. Comment the commit SHAs on the task in both cases.

Task IDs such as ABC-12 belong to fuda only. Never write task IDs into files, commit messages (merge commits included), branch names, or PR titles and bodies of the tracked repository.

Register follow-up work, deferred items, known problems and anything the user said to do later as tasks. When the work came from a task, pass that task's ID in related_to of create_task and name that task in the body.`
