# OAuth for remote MCP

## Goal

A native MCP client on the trusted tailnet can read and update tasks in explicitly granted projects without receiving the owner's static token. Keep existing CLI, stdio and web authentication. The feature is disabled unless configured; do not change Tailscale routing or expose the service publicly.

## Decisions

Embed the authorization server in milepost using a maintained OAuth library. Use authorization code with S256 PKCE; no password, implicit or client-credentials grants. Use an explicit HTTPS resource URL for discovery and audience binding rather than deriving authority from request headers. Access tokens expire after one hour; refresh grants expire after thirty days from the original exchange and rotate. Bind tokens to the registered client and approved grant. Persist opaque token digests, not bearer secrets. The existing owner credential remains the authority for approving and revoking grants; never give it to an MCP client. A grant records stable project IDs, not reusable prefixes, and a stable audit actor. Constrain native callbacks to registered loopback URIs and validate exact redirect, resource, and code verifier. Keep grant permissions independent of MCP session identity and enforce them server-side.

## Operation boundary

Separate read and write capabilities; a write grant must explicitly include read to browse. The read catalog covers usage guidance, scoped projects, task listing/search/detail and project metadata (milestones, labels, statuses and task types). Write access adds creation, title/body/status updates, comment creation and editing of comments from the same client, in-project reorder, linking/unlinking tasks that are both granted, and recording pull requests/branches. Never expose deletion, project management, cross-project moves, scheduling, refine or agent starts through a scoped grant. Use a separate MCP tool catalog for scoped clients. Check the owning project within the same transaction as mutations. Filter lists before pagination and return narrow projections that omit cross-project relations, linked sessions and administrative state.

## How the owner uses it

Keep the service inside the tailnet. Opt in to OAuth on an isolated instance first; register the remote URL in the local Codex CLI. Use its OAuth sign-in, approve only the intended projects and operations in the browser, and test against a disposable project. Revoke the grant when it is no longer needed. The static bearer remains usable for existing local flows, not the credential to supply to Codex. This does not depend on a personal Dot supporting custom remote MCP connections.

## Verification

Exercise OAuth discovery, approval, exchange, refresh, revocation and rejected credentials; validate read-only denial of mutations, project isolation and the write allowlist. Use temporary SQLite data for tests. Verify the intended workflow with the local Codex CLI while on the tailnet. Do not deploy to the owner's existing instance as part of this change.
