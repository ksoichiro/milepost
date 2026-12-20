# Remote MCP OAuth implementation plan

Spec: docs/superpowers/specs/2026-12-20-fuda-mcp-oauth-design.md

- [x] Add project-scoped task operations and test their authorization, projections and mutations against temporary SQLite data.
- [x] Add the persisted OAuth grant/client/token store and library-backed authorization, discovery, revocation and rotation. Test negative and positive cases before mounting handlers.
- [x] Register the separate scoped tool catalog and bind sessions and requests to the verified grant. Gate endpoints on explicit configuration; test the static-auth path too.
- [x] Document operator setup and verify Codex OAuth login against an isolated local HTTPS server, plus a read/write MCP integration test.
- [ ] Repeat with Codex on a Mac using an isolated tailnet preview (not the live tracker).
