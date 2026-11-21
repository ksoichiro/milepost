# Refine difficulty model selection plan

Design: `docs/superpowers/specs/2026-11-21-fuda-refine-difficulty-design.md`.

- [x] Add confined Claude and Codex classification with structured results and tests.
- [x] Persist lightweight model settings, distinguishing unset from disabled.
- [x] Resolve settings for each run, select a model and record the outcome.
- [x] Expose settings through the API and Preferences, and regenerate OpenAPI types.
Before integration, review the complete diff and run `make ci` and `make web-e2e`.
