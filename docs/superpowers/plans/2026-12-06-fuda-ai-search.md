# AI search plan

Spec: `docs/superpowers/specs/2026-12-06-fuda-ai-search-design.md`.

- [x] 1. Store: migration for `ai_searches`, `ai_search_matches` and the saved
  filter `text` and `judge` columns. Model types. Create, finish, fail,
  interrupt, get, list, retention, candidates for the judge step, saving with
  `search_id`, export and import of the new saved filter fields. Tests first.
- [x] 2. Refine: translate and judge prompts, claude and codex runners,
  `StartAISearch` and the run (query check, candidates, judge), interrupt in
  `Recover`. Tests with a fake runner and prompt tests.
- [x] 3. Server: start, get and list endpoints, saved filter input fields,
  OpenAPI and the web schema (`make openapi`). Tests.
- [x] 4. Web: API hooks, the AI search row, `ai` in the Tasks URL, rows
  restricted with reasons, saved AI search chips, the palette command. Tests.
- [x] 5. e2e: stub-claude cases and a search, save and re-apply flow.
- [x] 6. Docs: `docs/web-ui.md` Tasks section and README "Web UI".
