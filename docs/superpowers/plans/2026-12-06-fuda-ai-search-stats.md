# AI search stats plan

Spec: `docs/superpowers/specs/2026-12-06-fuda-ai-search-stats-design.md`.

- [x] Store: `model.AISearchStats` and `Store.AISearchStats(ctx, prefix, days,
  limit)`. Tests in `internal/store/aisearch_test.go`: counts by state and
  judged, conditions grouped with queries, judged searches with matches,
  failures grouped, days and limit ranges, unknown project.
- [x] API: `GET /api/v1/projects/{prefix}/ai-search-stats` with `days` and
  `limit`. Test in `internal/server/api_aisearch_test.go`. Regenerate
  `web/openapi.json` and the web schema.
- [x] Web: `useAISearchStats` and an "AI searches" section at the bottom of the
  Refine screen with "Search period (days)" and "Max searches". Vitest for the
  summary, empty state and the range fields, a default msw handler, and an
  e2e check at the end of `web/e2e/ai-search.spec.ts`.
- [x] Docs: the "Refine" section of `docs/web-ui.md`.
