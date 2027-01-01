# Plan: session limit and load of a runner

Spec: `docs/superpowers/specs/2027-01-01-milepost-runner-capacity-design.md`

- [x] Store: migration, `max_sessions`, working counts, the check in
  `CreateAgentSession` and `TakeAgentResume`, the load of a heartbeat
  (`internal/store/runner_capacity_test.go`)
- [x] Auto start and auto resume wait for a slot on the runner
  (`internal/autostart/remote_test.go`, `internal/autoresume/resumer_test.go`)
- [x] `internal/runner/load` reads CPU and memory on macOS and Linux, and the
  worker sends it once the server accepts it
- [x] `web/openapi.json` and the generated types
- [x] Preferences "Runners": bars for the load, working sessions and the limit
- [x] Start agent, Start agents and the resume card know a full runner
- [x] `docs/web-ui.md`, `docs/configuration.md`, 5.6 of the Remote Runner design
