# AI search design

The Tasks view filter language (`internal/query/query.go`) has 12 keys and
full-text words. Some questions the owner asks of a backlog cannot be written
in it, for example "tasks an agent can finish on its own, without me doing
anything by hand". This design adds an AI search to the Tasks view: the owner
writes the condition in their own words, an AI turns it into a filter, and when
the filter cannot say all of it, the AI reads the remaining candidate tasks and
picks the matching ones with a reason each. Every run is recorded, so frequent
conditions can later become deterministic filters, and a condition can be saved
as a chip next to the saved filters.

Out of scope (separate tasks): analysing the records to propose filters or new
filter keys, and starting agents on the results in bulk.

## How the owner uses it

When: the owner looks for tasks by a condition the filter keys cannot express,
such as "what can I hand to an agent now without doing anything myself", or
does not want to remember the filter syntax.

Where: the Tasks view of a project, on the desktop and in the phone PWA. The
"AI search" button (a sparkle icon) sits right after the filter box. A saved AI
search is a chip in the saved filter row, and "Filter: name" in the palette.

Steps:

1. Press "AI search". A row opens under the toolbar with a text box ("Describe
   the tasks to find") and a Search button. It says that the search uses the
   Refine AI and can take a minute.
2. Write the condition and press Search (or Enter). The row shows "Searching"
   with the condition and a turning mark, so the owner can see it is still at
   work. The list stays as it was meanwhile. Close hides the row and leaves the
   run to finish on its own. It does not stop it.
3. When the AI is done:
   - The filter it wrote is put in the filter box and applied, so the list is
     narrowed by it. The owner can edit it there like any typed filter.
   - The row says how the result was made. "Filter" means the whole condition
     became the filter: the same list comes back every time. "AI picked" means
     the filter could not say everything: the row shows what the AI judged by
     reading the tasks (for example "needs no manual step"), the list shows
     only the tasks it picked, and each of them shows its reason under the
     title. The row says that running it again can give a different result.
   - When the AI picked nothing, the list is empty and the row says so.
4. Save: press Save in the row, type a name and press Save. The search becomes
   a chip in the saved filter row, marked with the sparkle icon.
5. Done: press Close (×). The row closes and the list goes back to the filter
   in the filter box alone (the AI's picks are no longer applied). Clear the
   filter box to see everything again.
   Until then the search stays: opening another screen (Labels, Ask, another
   project) and coming back to the project's Tasks shows it again with its
   filter. A row that was opened but not searched yet belongs to its project:
   moving to another project closes it.

Using a saved AI search: tap its chip, or pick "Filter: name" in the palette.

- A "Filter" search puts its saved filter in the box at once, without the AI.
- An "AI picked" search starts a new run with its condition (step 2 onward).
  Its chip says, in its tooltip, that it runs the AI and takes time.

Renaming and deleting a saved AI search work as for any saved filter (Edit in
the saved filter row). Saved AI searches are shared by every project, like the
saved filters, and each run reads the project that is open.

What it does not do: it does not change tasks, start agents, or create tasks.
It only reads the open project's tasks. It does not read the repository.

Errors: when the run fails (no AI configured, a sign-in is needed, a timeout),
the row shows the reason with "Search again" and Close.

## Behavior

### Running a search

`POST /api/v1/projects/{key}/ai-searches` with `{text, saved_filter_id?}`
records a running search and returns it (201). The run uses the Refine backend
and model of the server (the same as "Find duplicates"), not the Ask agent
settings, because it is one call with no tools and no session. Without a
configured Refine runner the endpoint answers 503, as Refine does. The text is
1 to 1000 characters.

`GET /api/v1/ai-searches/{id}` returns the search with its matches. The web UI
polls it while it is running.

The run has two steps, both with no tools (the prompt carries the data):

1. Translate. The prompt gives the condition, the filter language (keys,
   values, negation, quoting, the default "open only" rule) and the project's
   statuses with their categories, task types, labels and milestones. The AI
   returns `query` (filter text, may be empty), `complete` (true when the
   filter says the whole condition) and `remainder` (what the filter could not
   say, in the project's language; empty when complete). The server checks the
   query: a `project:` term is not allowed (the run is for the open project),
   and the query must be accepted by the task list. A query that fails either
   check is dropped (empty query, not complete), so the second step judges the
   whole condition.
2. Judge, only when not complete. The candidates are the project's tasks that
   the task list shows for the query (open ones unless the query says
   otherwise), up to 500, most recently updated first. Each candidate is shown
   with its ID, status and category, priority, labels, title, body and newest
   comments, cut down to the same 200 KB budget as the relation scan. The AI
   returns the matching task IDs with a one sentence reason each. IDs that
   are not candidates are dropped, and at most 100 matches are kept. With no
   candidates the step is skipped and the search finishes with no matches.

The search is `succeeded` with `judged` false for a complete translation and
true when step 2 ran, or `failed` with an error. Searches still running when
the server starts are marked failed ("interrupted by a restart").

### Record

Each search is kept in `ai_searches`: project, actor, backend, the condition,
the translated query, `judged`, `remainder`, how many candidates were shown,
state and error, created and finished times, the saved filter it ran from (when
started from a chip) and `saved` (set when a saved filter is created from it).
The matches are in `ai_search_matches` (task and reason, in order). The newest
1000 searches are kept: creating one deletes older ones beyond that. The
records are not part of the export snapshot. `GET
/api/v1/projects/{key}/ai-searches?limit=` lists the newest searches of a
project (default 50, at most 200), for later analysis.

### Saving

A saved filter gains `text` (the condition of an AI search, empty for a plain
filter) and `judge` (the search needs the AI's judgment). `POST
/api/v1/saved-filters` accepts `text`, `judge` and `search_id`. A saved filter
needs a query unless it has a text. With `search_id` the search is marked
saved in the same transaction (an unknown ID is 404). Saved filters with a text
are exported and imported with the rest.

Applying a saved filter in the web UI: with `judge` false, its query is put in
the filter box. With `judge` true, a new search starts with its text and its
ID as `saved_filter_id`.

### Web UI state

The search on screen is `ai=<search ID>` in the Tasks URL, so a reload or the
palette can show it. When a search succeeds the page puts its query in `q`
once. Close removes `ai`. While `ai` is set, the page remembers it per project
with `q`, next to the remembered group and done, and fills both in when the
list is entered with neither `ai` nor `q` in the URL (the rail link, or coming
back from another project, also while the search is still running). Close
forgets them. The open row without a search is page state tied to the project
it was opened in. With an `ai` search that is judged and succeeded, the
list shows only the matched tasks among those of the filter, and each row shows
the reason. A chip of an AI search is pressed when its run is on screen (judge)
or its query is in the box (filter).

## Tests

- store: create, finish (query, judged, matches filtered to candidates, cap),
  fail, interrupt, list, retention, saving with `search_id` marks the search,
  saved filter with text and no query, export and import keep `text` and
  `judge`.
- refine: translate and judge prompts and parsing for claude and codex, the
  run with a complete translation (no judge call), with a remainder (judge
  call with the candidates), an invalid query dropped, no candidates.
- server: start (503 without refine, 422 empty text), get, list.
- web: the AI search row (open, search, running, result modes, save, close),
  the chip and palette behavior for both kinds, rows restricted with reasons.
- e2e: search, save, re-apply, against a stubbed Refine runner.
