# fuda Codex backend, slice 1 plan

Spec: `docs/superpowers/specs/2026-11-04-fuda-codex-backend-design.md`.

- [x] Share the process runner and the parsers between the claude and codex runners.
- [x] `CodexRunner` with argv, strict schemas, failure classification (tests with a stub and recorded samples).
- [x] `ResolveCodex`, `refine.backend` and `refine.codex_path` in config, with validation.
- [x] Backend-aware blank-check default in the manager.
- [x] Pick the runner in `newRefineManager`.
- [x] README, `deploy/README.md`, and a gated live test.
