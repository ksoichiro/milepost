# Security policy

## Reporting a vulnerability

Report vulnerabilities privately through GitHub: open the repository's
**Security** tab and choose **Report a vulnerability** (GitHub's private
vulnerability reporting). Do not open a public issue for a security problem.

Include what you found, how to reproduce it, and the version or commit you
tested. milepost is maintained by one person in their spare time, so there is
no fixed response time, but every report is read.

Only the latest commit on `main` is supported. There are no maintained release
branches.

## Threat model

milepost is a personal tool. It is designed to run on one machine owned by one
person and to be reached from that person's own devices over a private network
such as a Tailscale tailnet. It is not designed to be exposed to the internet
directly. Reports that assume a deployment outside this model are still
welcome, but the defaults below are deliberate.

Other machines of the same person can be registered as runners, which run AI
jobs and agent sessions for the server. This is optional. The sections below
describe the server, and "Runners on other machines" describes what a runner
adds to them.

### Network

- The server binds to `127.0.0.1:3832` and does not speak TLS. TLS is expected
  to be terminated in front of it by `tailscale serve`, which also limits who
  can reach it to the tailnet. See "HTTPS and remote access with Tailscale
  Serve" in [`deploy/README.md`](deploy/README.md).

### Authentication

- Authentication is an optional bearer token. With no token configured, the
  API accepts every request that reaches it. That is safe only while the
  server is reachable from localhost and a trusted tailnet. Runners cannot be
  added without a token.
- The token is looked up in this order: the `MILEPOST_TOKEN` environment
  variable, `token_command` in `~/.config/milepost/config.toml`, a token file
  (`~/.config/milepost/token` or `token_file`), and `token` in `config.toml`
  (deprecated). When a configured `token_command` or `token_file` fails, the
  server stops instead of starting without authentication. See "Optional
  bearer token" in [`deploy/README.md`](deploy/README.md).
- The token protects against other users and devices. It does not protect
  against an agent or process running as the same OS user on the server
  machine, which can read the token wherever it is stored.
- Runners, and the agent sessions on them, use tokens of their own instead of
  the server token. See "Runners on other machines" below.

### Starting agents

- The web UI can start agent sessions, which run commands on the server
  machine, or on a runner when the project lists one. The server enables this
  only when a token is configured. Without one the button is hidden and the API
  answers 403. See "Starting agents from milepost" in
  [`deploy/README.md`](deploy/README.md).

### Terminal

- **Commands can be run directly from the web UI.** The terminal is a login shell
  on the server machine, or on a runner when the project lists one, with the
  rights of the user that runs milepost there. Whoever has the server token can
  open one. Starting an agent already allowed the same, but the terminal needs no
  agent and has no permission checks in between.
- It is available only when a token is configured. Without one the buttons are
  hidden and the API answers 403. Runner tokens, the tokens of agent sessions and
  requests that name an agent as their actor are refused too. The actor is only
  a name, so that last check does not stop a process that has the server token.
- A shell starts only in the worktree of a session or the repository of a project.
  That is where it starts, not a limit: the shell can go anywhere the user can.
- milepost does not write what is typed or printed to the database, a file or a
  log. The server and the process that runs the shell keep the last 256 KiB in
  memory, so that the browser can show it again. The output passes through the
  server also when the shell is on a runner.

### Runners on other machines

A runner runs Refine and the other AI jobs, Ask and agent sessions, and does the
Git and `gh` work that belongs to them. The reasoning is in section 8 of
[the remote runner design](docs/superpowers/specs/2026-12-27-milepost-remote-runner-design.md).

- **A runner trusts the server completely.** Whoever controls the server, or has
  the server token, can run commands on every registered runner with the rights
  of the user that runs `milepost runner run`. That includes an agent on the
  server machine, which can read the server token. Treat the host of the server
  like your own machine, also when it is a cloud host, and register a machine
  only if you accept this. "Secure the VPS" in
  [`deploy/README.md`](deploy/README.md) has the steps for a cloud host.
- The runner connects to the server and opens no port for it. It refuses a server
  URL that is neither `https` nor loopback. milepost does not check that the
  connection stays inside the tailnet. That depends on how you expose the server.
- A runner is registered with a one-time code that is valid for 10 minutes, and
  gets a runner token in exchange. The token opens only the runner endpoints. It
  is stored in `runner.toml`, which the runner refuses to read when other users
  can. The server stores only hashes of the code and the token.
- Each launch of an agent session on a runner gets a session token, which the
  server also stores only as a hash. It opens a fixed list of API routes: those
  of its own session, reading the projects and tasks of the whole server, and
  writing tasks, comments, milestones, links and similar records in projects that
  list the runner. It can also create tasks in the Inbox. Project settings,
  deleting tasks, starting other sessions, merging through milepost, runner
  management and `/mcp` are closed to it.
- The token of an Ask chat about a task can also update that one task, its status
  included, and comment on it when its project does not list the runner, such as
  the Inbox. Other tasks of that project stay closed to it.
- The token of an Ask chat can also create a project with an empty repository on
  the chat's own runner, with Refine auto start and Agent auto start on, and move
  the task of the chat there. It can set only the prefix, name, description and
  language of that project. The agent is told to ask you first, but the server
  cannot check that it did. Sessions that start on their own in such a project
  run on that runner, not on the server machine.
- The session token limits the milepost API, not the agent. An agent runs as the
  runner's OS user, so it can use what that user can, such as a signed-in `gh`,
  and can read the runner token. Do not keep the server token on a runner, because
  an agent there could read it and would no longer be limited.
- An agent on a runner can cause a session on the server machine when a project
  lists both that runner and `local` and starts Todo tasks automatically. Keep
  `local` out of the list if you do not want that.
- The server receives the conversations of agent sessions, the logs of AI jobs,
  tool error output, and the repository content that its screens show. For each
  tool a runner reports whether it is found, its version and whether it is signed
  in, not its credentials.
- Revoking a runner ends its token and its session tokens on the next request. It
  deletes nothing on that machine, and an agent that is already running there
  goes on until its host reaches the server and is refused.

### MCP endpoint

- `/mcp` rejects requests whose `Host` header is not a loopback address with
  403, as a defence against DNS rebinding. `mcp_remote = true` in
  `config.toml` (or `MILEPOST_MCP_REMOTE=1`) lifts this so other devices can use
  `/mcp` through Tailscale Serve. Set a token whenever you enable it. See
  "Remote `/mcp` through Tailscale Serve" in
  [`deploy/README.md`](deploy/README.md).
- When explicitly enabled, OAuth adds a separate scoped MCP credential.
  The server requires an HTTPS origin behind the trusted proxy and a
  loopback listener. It pins audience to that origin's `/mcp` and uses
  authorization code plus S256 PKCE with registered loopback callbacks.
- Approvals bind a native client to specific project IDs, read/write scope
  and an audit actor. OAuth credentials do not authenticate the regular
  API and cannot manage grants, delete tasks, or start agents. Access
  tokens are short-lived; token and code digests, not raw bearer secrets,
  are persisted. Rotate or revoke a grant if its credential is exposed.
