# Repository URL in the MCP project list: implementation plan

Spec: `docs/superpowers/specs/2026-12-25-fuda-mcp-repo-url-design.md`.

One pull request, one commit per task. Test first in each task. No migration,
no change to the REST API, so `web/openapi.json` and `schema.d.ts` must not
change.

`repourl.Origin` caches per path for a minute: in tests, set the origin before
the first `list_projects` call and use a new `t.TempDir()` for each case.

- [x] **Task 1: regular `list_projects`.**
  - Tests in `internal/mcp/mcp_test.go`, next to
    `TestListProjectsTextShowsRepoPath`: a project whose checkout has the
    origin `https://user:token@github.com/o/r.git` gives
    `"repo_url": "https://github.com/o/r"` in the structured result and
    `[repo: https://github.com/o/r]` after the path in the text. Neither
    contains `user:` or `token`. A project without an origin has
    `"repo_url": ""` and no `[repo: ` in its line. `open_task_count` is not in
    the result.
  - `internal/client/client.go`: add `ListProjectSummaries`, the same request
    as `ListProjects` decoded into `[]model.ProjectSummary`. `ListProjects`
    keeps its type for the CLI and the hooks.
  - `internal/mcp/tools.go`: `list_projects` calls it and returns items of a
    local struct that embeds `model.Project` and adds
    `RepoURL string` with the JSON name `repo_url`. Print `[repo: <url>]` right
    after the path. Extend the tool description (spec 4.3).
- [x] **Task 2: scoped `list_projects`.**
  - Tests in `internal/store/mcp_scope_test.go`: the granted project has the
    URL and the other project is not listed; `""` without `repo_path`, without
    an origin and with a local path as origin; credentials in the origin do
    not appear in the marshalled result.
  - `internal/store/mcp_scope.go`: add `RepoURL` (`repo_url`, no `omitempty`)
    to `MCPProject`. In `Projects`, call the origin lookup for allowed projects
    only (the caller passes `runner.RepoReader.OriginURL`), after `ListProjects` has returned, so no transaction is open while
    git runs. The comment on `MCPTasks` keeps "never returns local repository
    paths" and says that the GitHub URL is returned.
  - `internal/server/oauth_test.go`, `TestRemoteOAuthMCP`: give the granted
    project a checkout with an origin, then assert that `list_projects`
    contains `repo_url` with the URL and contains neither `repo_path` nor the
    directory.
- [x] **Task 3: what agents are told.**
  - Tests: add `repo_url` to the want list of
    `TestServerAdvertisesInstructions` and leave its 2000 byte limit alone. In
    `TestRemoteOAuthMCP`, check that the scoped `list_projects` description and
    the `get_usage_docs` text name `repo_url`.
  - `internal/mcp/instructions.go`: replace the text from "the project for the
    current repository" to "ask the user." with the following (1998 bytes in
    total):

    ```
    the current repository's project is the one whose repo_path (see list_projects) equals its main checkout (in a git worktree, the parent of "git rev-parse --git-common-dir"). On another machine, match repo_url to origin. If none matches, ask the user.
    ```

  - `internal/mcp/scoped.go`: extend the `list_projects` description and the
    `get_usage_docs` text (spec 4.3).
- [x] **Task 4: documentation.**
  - `deploy/README.md`, "Scoped OAuth for remote MCP": a grant lets the client
    read the granted projects' tasks and their GitHub repository URL, which
    names a private repository too, but gives no access to GitHub. Say what to
    check when the URL is missing (spec 7).
  - `docs/web-ui.md`, "Approve a remote MCP client": one sentence that the
    client also sees the repository URL of each granted project.
- [ ] **Task 5: verification.**
  - `go test ./internal/client ./internal/mcp ./internal/store ./internal/server ./internal/repourl`
    and `golangci-lint run` on the touched packages.
  - Run verify-change: on a throwaway server, call `list_projects` through the
    regular MCP endpoint and, with an OAuth grant, through the scoped one.
  - Open the pull request and quote the result of the four CI jobs.
