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

Running agents on other machines than the server is being built. A machine can
be registered as a runner today, and the server can ask it to check a repository
path and to report its tools, models and usage. It gets a token of its own that
opens only the runner endpoints, and the server stores only the hash. Agents do
not run there yet. The trust model is in sections 8.1 to 8.4 of
[the remote runner design](docs/superpowers/specs/2026-12-27-milepost-remote-runner-design.md).
Everything below describes the single-machine setup.

### Network

- The server binds to `127.0.0.1:3832` and does not speak TLS. TLS is expected
  to be terminated in front of it by `tailscale serve`, which also limits who
  can reach it to the tailnet. See "HTTPS and remote access with Tailscale
  Serve" in [`deploy/README.md`](deploy/README.md).

### Authentication

- Authentication is an optional bearer token. With no token configured, the
  API accepts every request that reaches it. That is safe only while the
  server is reachable from localhost and a trusted tailnet.
- The token is looked up in this order: the `MILEPOST_TOKEN` environment
  variable, `token_command` in `~/.config/milepost/config.toml`, a token file
  (`~/.config/milepost/token` or `token_file`), and `token` in `config.toml`
  (deprecated). When a configured `token_command` or `token_file` fails, the
  server stops instead of starting without authentication. See "Optional
  bearer token" in [`deploy/README.md`](deploy/README.md).
- The token protects against other users and devices. It does not protect
  against an agent or process running as the same OS user, which can read the
  token wherever it is stored.

### Starting agents

- The web UI can start agent sessions, which run commands on the server
  machine. The server enables this only when a token is configured. Without
  one the button is hidden and the API answers 403. See "Starting agents from
  milepost" in [`deploy/README.md`](deploy/README.md).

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
