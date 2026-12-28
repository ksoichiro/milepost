# Repository URL in the MCP project list

Status: approved by the owner on 2026-12-25. Extends the remote MCP OAuth design
(`2026-12-20-fuda-mcp-oauth-design.md`), which wins where this document is
silent.

## 1. Intent

An agent on a machine that cannot see milepost's disk should be able to find
the GitHub repository of a task from the task ID and MCP alone: take the
prefix of the ID, call `list_projects`, read the URL.

Today neither MCP server tells it. The regular one returns `repo_path`, a path
on the server's machine. The scoped one, which remote OAuth clients use,
returns only `prefix` and `name`.

## 2. What exists already

- `GET /api/v1/projects` returns `repo_url` on every project
  (`model.ProjectSummary`). `internal/repourl` reads the `origin` remote of
  `repo_path` and turns it into `https://github.com/<owner>/<repo>`. The web UI
  uses it to link `#123`.
- `client.ListProjects` decodes that response into `[]model.Project`, which
  has no such field, so the URL is dropped before it reaches the MCP tool.
- `repourl.Origin` never fails: no path, no checkout, no origin, a git error
  or an origin outside github.com all give `""`. It drops credentials in the
  remote URL, limits git to 3 seconds and caches each path for a minute.

So the regular server only has to stop dropping the value, and the scoped one
has to fill it in.

## 3. Decisions

- **Reuse `repo_url`.** No second field such as `repo_web_url`: two names for
  one value on the same project would have to be explained forever.
  `repo_clone_url` stays what it is, the address milepost cloned from.
- **Reuse `internal/repourl`.** No new git code. `gitstate` has its own
  `webURL`, which accepts any host, for the branch graph and Merged screens.
  Merging the two would change what those screens or the `#123` links do, so
  it is not part of this change.
- **GitHub only.** An origin on another host gives `""`, as in the web UI.
- **No setting, no column.** The value follows `git remote set-url` within a
  minute.
- **Read on the server.** The stdio MCP server may talk to a milepost on
  another machine, so the MCP layer must not run git itself.
- **Through `runner.RepoReader`.** Both servers read the origin with its
  `OriginURL`, as the REST list does, so a project whose checkout is on another
  machine gets the same answer from each. The store receives the function and
  runs no git itself.
- **`store.ListProjects` stays free of git.** The disk screen, the hooks and
  the OAuth consent call it or its endpoint for other reasons.
- **The raw remote is never returned**, in any field or error. To clone,
  a client appends `.git` or uses the URL as it is.

## 4. Behavior

### 4.1 Regular MCP server

`list_projects` returns every field it returns today plus `repo_url`, which is
`""` when unknown. The counts of the REST list (`open_task_count` and the
others) are not added; they are badges for the web UI.

The text shows the URL after the path, only when there is one:

```
- MOD: Module (/Users/you/src/mod) [repo: https://github.com/you/mod] [language: ja]
```

### 4.2 Scoped MCP server

Each project gains `repo_url`, always present, `""` when unknown:

```json
[{"prefix": "MOD", "name": "Module", "repo_url": "https://github.com/you/mod"}]
```

Only granted projects are looked up: git does not run for the others.
`repo_path` is still never returned.

### 4.3 What agents are told

- Both `list_projects` descriptions say that `repo_url` is the project's
  GitHub repository and is the way to find it without access to the server's
  disk.
- The regular server's `Instructions` say to match `repo_url` against `origin`
  on another machine. They may be at most 2000 bytes and are at 1999, so the
  "Projects" paragraph is reworded to make room. The limit is not raised.
- The scoped server sends no `Instructions`. Its `get_usage_docs` text says it
  instead: the prefix of a task ID names the project, and `repo_url` of that
  project is the repository.

## 5. Privacy

For a private repository the URL is not public information: it reveals the
owner and the repository name. It gives no access, and a client granted a
project can already read its tasks, which name the repository in many places.
It is therefore part of the read scope, without a new scope or a setting.

Two consequences:

- Grants approved before this change also see the URL after the update. The
  owner can revoke a grant that should not.
- The operator documentation lists the repository URL among the things a
  grant reveals.

A URL is not access. Whether the remote agent can clone or push depends on
credentials on its own machine, which milepost does not provide.

## 6. Cost

At most one `git config --get` per granted project and minute, on the local
disk. The lookups run one after the other, as in the REST list. The limit of
3 seconds is per project, so a stalled disk could add up; the REST list has
the same property and has not needed more.

## 7. How the owner uses it

- **When.** The owner asks an agent on another machine to work on a task, for
  example "do MOD-12", without naming the repository.
- **Where.** In that agent's client, connected to milepost over MCP. There is
  no new screen, command or setting in milepost.
- **What happens.** The agent calls `list_projects`, finds `MOD` and reads its
  `repo_url`. It clones that repository or picks the matching checkout.
- **What it does not do.** It does not give the agent access to GitHub, and it
  does not start an agent.
- **When the URL is missing.** Check that the project has a repository path in
  its Settings and that `git remote get-url origin` there names a github.com
  repository. A corrected remote shows up within a minute. The inbox and
  projects that merge locally without a remote have no URL.

## 8. Not in this change

- `get_task` does not carry the URL. The prefix leads to it.
- `GET /api/v1/projects/{prefix}` still has no `repo_url`.
- Hosts other than github.com, and `ssh://` remotes with a port, which
  `repourl` does not recognise today.

## 9. Testing

- Regular server: URL in the structured result and in the text; `""` and no
  `[repo: ]` without an origin; the web UI counts are absent.
- Scoped store: URL for a granted project, nothing about a project outside the
  grant, `""` without a path, without an origin and with a local path origin.
- An origin with `user:token@` leaves neither in the output of either server.
- Scoped server over HTTP with an OAuth token: `repo_url` present, `repo_path`
  absent.
- Instructions, descriptions and the scoped usage text name `repo_url`; the
  2000 byte limit still holds.
