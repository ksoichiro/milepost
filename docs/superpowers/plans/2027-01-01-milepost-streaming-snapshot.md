# Plan: export and import in pieces

Spec: `docs/superpowers/specs/2027-01-01-milepost-streaming-snapshot-design.md`

- [x] `internal/snapshot`: writer and reader (`snapshot_test.go`)
- [x] Store: `ExportStream` and `ImportSource`, one task at a time. `Export` and
  `Import` are built on them (`internal/store/data_test.go`)
- [x] Server: both operations through a temporary file, schema and image checks
  per task, unchanged `web/openapi.json` (`internal/server/api_data_test.go`)
- [x] Client: `ExportTo` and `ImportFrom`
- [x] Markdown: `Renderer` with an outline of the tasks
  (`internal/export/markdown/render_test.go`)
- [x] `milepost data export` and `data import` use them
  (`internal/cli/data_test.go`)
- [x] `deploy/README.md`, `README.md`, 4.11 of the main design, 4.5 of the polish
  design
- [x] Measure with 10000 tasks of 10 comments on Linux with 1 GB of memory and
  2 GB of swap, and compare the content after a round trip
