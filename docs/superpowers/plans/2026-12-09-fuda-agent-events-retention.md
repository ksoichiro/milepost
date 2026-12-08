# Agent events retention plan

Spec: `docs/superpowers/specs/2026-12-09-fuda-agent-events-retention-design.md`.

- [ ] 1. Migration `events_omitted_at` on `agent_sessions`. Store: setting
  `agent_events_retention_days` (get, set, range 0 to 3650, default 90).
- [ ] 2. Store: `OmitOldAgentEvents(ctx, now, retention)` and the payload
  rewrite, with tests (eligibility, idempotence, resume, readers unchanged).
- [ ] 3. Settings API: field in `Settings` and `UpdateSettingsInput`, refine
  manager read and write, `web/openapi.json` and `schema.d.ts`.
- [ ] 4. `agent.Manager.RunEventOmitter`, started in `internal/cli/server.go`.
- [ ] 5. Web: Preferences field "Agent output retention", the omitted note in
  the timeline, `docs/web-ui.md`.
- [ ] 6. `make ci`, `make web-e2e`, verify-change, PR.
