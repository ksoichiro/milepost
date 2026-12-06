# AI search stats design

The AI search of the Tasks view (`2026-12-06-fuda-ai-search-design.md`)
records every run in `ai_searches` and `ai_search_matches`. Nothing reads those
records yet. This design adds a summary of them to the Refine screen, so the
owner can see which conditions are asked, which ones the filter language could
say on its own, what the AI picked when it could not, and why searches failed.
That tells which filter keys or prompt changes are worth a task.

The summary only counts. It does not call an AI and does not propose changes:
adding filter keys or editing the prompts are separate tasks the owner creates
after reading it.

## How the owner uses it

When: after the AI search has been used for a while, to decide whether a
condition asked again and again should become a filter key, whether the
translate or judge prompt needs work, or why searches fail.

Where: the Refine screen of a project (Rail, or "Refine" in the palette), in the
"AI searches" section at the bottom, below the analyses. It is there on the
desktop and in the phone PWA.

Steps:

1. Open the Refine screen and scroll to "AI searches". The section shows the
   summary of all the project's recorded searches at once. There is nothing to
   run: it is counted from the records each time the screen opens.
2. To look at a narrower range, set "Search period (days)" (empty means all recorded
   searches) and "Max searches" (the newest ones to count, 1000 by default).
   The summary follows the fields as they change. A value out of range is
   marked invalid and the summary keeps the last valid range.
3. Read the parts of the summary:
   - Totals: how many searches are counted and since when, how many succeeded,
     failed or are still running, how many succeeded with the filter alone
     ("Filter") and how many needed the AI to read the tasks ("AI picked"),
     with their share, how many were saved or started from a saved filter, the
     backends used, and the average and longest time a search took.
   - Conditions: each distinct condition with how many times it ran, the
     filters it was translated to, how many of its runs were "AI picked",
     whether it was saved and how many runs came from a saved filter. The most
     asked come first.
   - AI picked: each search that needed the AI to read the tasks, newest
     first, with what the filter could not say (the remainder), how many tasks
     the AI picked out of how many it read, and, when opened, the picked tasks
     with the AI's reason for each.
   - Failures: each distinct error message with how many searches failed with
     it and when it last happened.
4. When the summary shows something worth changing (a remainder that keeps
   coming back, a frequent error), create a task for it. The screen does not do
   that.

What it does not do: it does not change searches, saved filters, prompts or
tasks, and it does not call the AI. It reads only the open project's records.
Searches deleted by the 1000 limit (all projects together) are not counted.

## Behavior

`GET /api/v1/projects/{prefix}/ai-search-stats?days=&limit=` returns the
summary of the project's searches. `days` (0 to 365, 0 or unset for no limit)
keeps searches created in the last `days` days. `limit` (1 to 1000, 1000 when
unset) keeps the newest that many of them. An unknown project is 404.

The summary (`model.AISearchStats`):

- `searches`, `oldest` and `newest` (created times, null with no searches).
- `succeeded`, `failed`, `running`.
- `filter_only` and `judged`: succeeded searches with `judged` false and true.
- `saved` (searches a saved filter was created from) and `from_saved_filter`
  (searches started from a saved filter).
- `average_seconds` and `longest_seconds` over finished searches, from
  `created_at` to `finished_at`.
- `backends`: backend and count, most used first.
- `conditions`: per distinct text, `count`, `queries` (the distinct non-empty
  filters it was translated to, most used first), `judged`, `saved` (true when
  any of its runs was saved), `from_saved_filter` and `last_at`. Most runs
  first, then the newest.
- `judged_searches`: the succeeded searches with `judged` true, newest first,
  each with id, text, query, remainder, compared, created time and matches
  (display ID, title, reason in the AI's order).
- `failures`: per distinct error text, `count` and `last_at`. Most first.

The store reads the records in one read transaction and counts them in Go. The
records are at most 1000, so no paging is needed.

The web UI fetches the summary with the fields as query parameters. It does not
poll: a reload or reopening the screen shows new searches.
