# fuda web UI: design for roadmap slice 2

Date: 2026-10-24. Status: draft for review.

Refines section 4.9 and 4.10 of
[the fuda design](2026-10-24-fuda-design.md). Where this document and
section 4.9 disagree, this document wins; section 4.9 has been amended
to point here. Everything else in the main design (domain model, API,
architecture, decisions not to reopen) still applies unchanged.

## 1. Intent

The web UI exists for one recurring moment: the owner's morning triage.
The owner opens the project they care about today, scans the open tasks
roughly in priority order, opens the promising ones, fixes a body or a
priority where needed, decides which tasks to hand to an agent, copies
the task ID into Claude Code (or Paseo), and moves on to the next
project. Ten to twenty minutes, mostly on a MacBook, occasionally a
glance from a phone.

Two facts from the conversation shape everything below:

- **"Ready to start" means "the body is detailed enough."** The owner
  today keeps tasks as one-line entries in a Markdown file and treats a
  vague line as "needs refinement first." Dependencies between tasks are
  rare in the owner's mod projects. So the list must make body richness
  visible at a glance, and does not need to emphasize blocking or trees.
- **Handoff to an agent is manual for now.** The owner copies the ID and
  tells Claude Code "do MOD-42". Launching agents from the UI is a
  later slice (the events table in 4.13 is the hook). The UI only has
  to make that copy a single keystroke.

The owner named Linear as the reference for feel: fast, keyboard first,
and the same actions available in every view. Jira is the anti
reference: capabilities that exist only in certain views.

## 2. Goals, non-goals, anti-goals

### Goals

- Morning triage of one project in a few minutes without touching the
  mouse: move, open, edit priority/status/body, copy ID, next.
- Every list view (grouped by priority, status, or milestone) supports
  the same operations: inline edit, create, move, open.
- Body richness visible in the list row.
- Works on a phone over Tailscale as an installed PWA for reading and
  light edits.
- Shipped inside the existing binary; `fuda server run` serves it.

### Non-goals (this slice)

- Launching agents from the UI.
- Drag and drop reordering (slice 3; this slice ships keyboard and
  button moves).
- Offline write queue (slice 4). Offline is read-only with a visible
  indicator. Built later, see the offline write queue design.
- LLM-based readiness labeling, task templates, automatic refinement.
  Mentioned by the owner as future ideas; nothing here should block them.
- Cross-project task lists. Search is cross-project; the task list is
  per project.
- Multi-user concerns (presence, per-user settings on the server).
- A rich Markdown editor. A plain textarea with preview is enough. (Lifted
  later: `2026-11-21-fuda-live-markdown-editor-design.md`.)

### Anti-goals

The owner's own words for failure: "slow" and "my action didn't take."
Concretely, the UI has failed if:

- Any common action (open task, change priority, navigate rows) waits
  visibly on the network before reflecting on screen.
- An edit silently does not persist, or persists without the UI showing
  that it did.
- Switching between group modes or projects loses the user's place or
  filter.
- A capability exists in one grouping or screen size but not another.

## 3. Constraints

- Server, API, store, CLI, and MCP from slice 1 are done and on `main`.
  The web UI is an HTTP client of the existing `/api/v1` and changes the
  server only where this document says so (section 4.16).
- `internal/server.Options.Static` and the SPA fallback handler already
  exist but nothing wires an embedded filesystem into them yet.
- Stack is fixed by the main design: React 19, TypeScript, Vite, pnpm,
  embedded in the Go binary. Go 1.26.
- Served over `https://<machine>.<tailnet>.ts.net` through Tailscale
  Serve in production and over `http://127.0.0.1:3832` in development.
  The service worker is required only under the former.
- The optional bearer token (`FUDA_TOKEN`) protects `/api/` and `/mcp`.
  Static files are not protected. The UI must work with and without a
  token.
- One human user. No login, no roles. The actor name sent by the web UI
  is a client setting, default `owner`.
- Identifiers, code, comments, and documentation in English. UI strings
  are English in this slice; the owner reads English UIs daily.

## 4. Decisions

### 4.1 Screens and layout

On wide screens (at and above 1024px) the app is a three-pane layout:

1. **Left rail** (about 180px): project list with each project's open
   task count, then the current project's sections (Tasks, Milestones,
   Settings), then a search affordance that opens the command palette.
   The project list is a dropdown behind one button for the current
   project, so the rail's height does not grow with the number of
   projects (see `2026-12-16-fuda-rail-project-switcher-design.md`).
   The bottom of the rail shows the running server's version (the commit
   hash for untagged builds) in small muted text. The page reads it from
   `GET /api/v1/health`, not from a tag in `index.html`: the service worker
   serves a precached `index.html` that a deploy changing only the Go side
   never invalidates, while `/api/v1/` reads are network-first and fall back
   to the cached value only offline. It is hidden on the icon rail and
   hidden while the version is unknown.
2. **Main pane**: the current screen (task list, milestones, settings).
3. **Detail pane** (half of the window by default, 560px to 960px, resizable
   with the divider, only on the task
   list screen, see section 4.8 of the agent sessions design): the
   selected task. Hidden when no task is selected; the list takes the
   width.

On the task list screen the list and the detail pane each scroll on
their own, filling the window height, so opening, switching or closing a
task never moves the list. Switching tasks starts the detail pane at its
top.

On wide screens (1024px and up) the detail pane has a full screen toggle: a
button in its header bar and the `f` key. On, the list and the divider are
not rendered and the detail takes the whole main pane, in every tab. The left
rail is not touched (`Cmd+B` hides it separately). The saved detail width is
left alone, so turning it off brings the list and the pane back as they were.
`j`/`k` still switch tasks in full screen; the keys that edit a list row
(`c`, `p`, `s`, `t`, `m`) are off, as when the detail replaces the list below
1024px, and `Esc` still closes the detail. The choice is kept per browser
(4.13), so it stays across tasks and reloads. Below 1024px there is no
button, as the detail is already full width.

On wide screens the left rail can be hidden to give the main and detail
panes its width: a button at the top of the rail, to the right of the
brand, collapses it, and `Cmd+B` (`Ctrl+B`) toggles it. Collapsed, the
rail does not leave: it becomes the icon rail described below (56px, icons
with tooltips, Needs you counts as corner badges, the server version behind
an info icon), so every item stays operable. The brand name goes, and the
button, now "Show sidebar", stays in the brand row. The choice is kept per
browser (4.13). Narrower screens ignore it: the icon rail and the phone layout
always look as described below.

History buttons, "Go back" and "Go forward" (arrow icons), step through the browser
history one entry at a time, as the browser shortcuts do. The installed PWA has
no browser toolbar and a phone has no shortcut, so the screen carries them: in
the rail's brand row to the left of the hide button, beside the
"show sidebar" button when the rail is collapsed, and below 1024px in the same brand row
(icon rail) or at the start of the phone top bar. They are disabled when the
Navigation API (`navigation.canGoBack`, `canGoForward`) says there is nowhere to
go, and stay enabled where that API is missing. There is no app shortcut for
them (the browser's own keys already work), and they are not the task detail's
"Back", which closes the detail.

Between 768px and 1024px the left rail collapses to icons with a
tooltip. Below 768px (phones) the app is a single column: a top bar with
a project menu and search icon, the list, and a floating "+" button. The
task detail is a separate page reached by tapping a row, with a back
control. The same route serves both: `/p/MOD/tasks/MOD-42` renders as a
pane beside the list on wide screens and as a page on phones.

Visual design is plain and dense: 12.5 to 13px base font in the list,
system font stack by default (changeable, see 4.13), hairline separators,
no cards in the list. Dark mode
follows `prefers-color-scheme`; both themes are defined as CSS custom
property tokens from day one. Priority labels have fixed colors (P0 red,
P1 amber, P2 blue, P3 gray, none dim): same hue in both themes; the dark
theme may adjust lightness for contrast.

### 4.2 Routes

| Route | Screen |
|-------|--------|
| `/` | Redirect to the last visited project, else the first project, else a "create project" screen. |
| `/p/:prefix` | Task list. |
| `/p/:prefix/tasks/:id` | Task list with the detail pane/page for `:id`. |
| `/p/:prefix/milestones` | Milestones. |
| `/p/:prefix/settings` | Project settings. |
| `/preferences` | Client-side preferences (4.13). |

Task list state lives in the URL search params so that reload, back, and
sharing preserve it: `group=priority|status|milestone` (default
`priority`), `q=<filter>` (default empty), `done=1` to show finished
tasks. The last used `group` and `done` per project are also remembered
in `localStorage` and applied when the URL does not specify them.

### 4.3 Task list

**Data.** One request: `GET /api/v1/tasks?q=project:<prefix> <q>` with
`sort=rank` and a large page size (the project scale is tens to a few
hundred tasks; the UI pages through `next_cursor` until exhausted and
concatenates). The store hides `done` and `canceled` tasks unless the
query mentions `category:` or `open:`, so the UI sends `open:all` when
`done=1` and nothing extra otherwise. If the user's own filter already
contains `category:` or `open:`, that wins and the "Show finished"
toggle is shown disabled. Statuses, types, and milestones for the
project are fetched once and cached.

**Grouping.** Client side, from the loaded tasks. Three modes:

- `priority` (default): groups P0, P1, P2, P3, "No priority", in that
  order. Empty groups are hidden except that the group of the currently
  selected task is never hidden.
- `status`: groups in status `rank` order. Empty groups shown, so a
  status with no tasks is still a drop target for `c`.
- `milestone`: groups in milestone `rank` order, then "No milestone".
  Completed milestones' groups are hidden unless `done=1`.

Within every group the order is `rank`, which is the single project
wide ordering from the main design. Moving a task up or down moves it
relative to its neighbor in the current group (the UI sends
`before`/`after` with the neighbor's display ID), so manual order is
meaningful inside any grouping.

Drag and drop is specified in [the polish design](2026-10-25-fuda-polish-design.md).

**Row.** Fixed-height single line, left to right:

1. Display ID in monospace, dim.
2. **Richness bar**: three tiny segments. Computed client side from the
   body length after trimming: 0 characters lights none, under 80 lights
   one, under 400 lights two, 400 and over lights all three. Hovering
   shows the character count. This is a heuristic the owner accepted as
   a stand-in for a future LLM readiness label; keep it isolated in one
   function so it can be replaced by a server-provided field later.
3. Status dot (hollow gray for `backlog`, filled blue with a play
   triangle for `todo`, filled amber for `in_progress`, an amber ring with
   pause bars for `waiting`, filled green for `done`, strikethrough gray
   for `canceled`), with the status name in a tooltip. `todo` means ready
   to start, so it differs from `backlog` in shape as well as color, and
   `waiting` pairs with it as the paused counterpart.
4. Title, truncated with an ellipsis.
5. Parent display ID as a small dim label when the task has a parent.
6. Type chip, milestone chip (omitted when none).

Rows have no checkboxes and no multi-select in this slice.

**Selection and keyboard.** Exactly one row may be selected. Selection
survives regrouping, filtering, and data refetch (it follows the task
ID, not the index). If the selected task leaves the list (for example
it was marked done while `done` is off) the selection moves to the next
row. The keyboard map is in 4.7.

**Inline editing.** Clicking the priority chip, status dot, type chip,
or milestone chip, or pressing the corresponding key, opens a popover
anchored to the row with the choices for that field. Choosing applies
immediately with an optimistic update; the row moves to its new group
and stays selected. Title editing (`e` or a double click on the title)
turns the title into an input in place; Enter saves, Escape cancels,
blur saves.

**Opening the detail.** A click selects a row; a double click anywhere
on it except the title and the chips opens its detail, as Enter does, so
the mouse alone reaches the detail. Enter (or a double click) on the row
whose detail is already open focuses the detail's description, so the
keys alone reach a field while the first Enter still leaves `j`/`k`
browsing the list. With the detail open, `e` focuses the detail's title
and `r` its comment box. Escape in any of these fields only leaves the
field; a second Escape closes the detail.

**Create.** `c` (or the "+" in a group header, or the phone's floating
button) inserts an empty editable row at the top of the current group
with the group's value prefilled (priority, status, or milestone
according to the mode). Enter creates the task with that title and
`position: top` (the create endpoint already accepts `position`), then
the row is selected; Escape discards. The body is written afterwards in
the detail pane. With no row selected, `c` targets the first visible
group; in priority mode with no tasks at all it targets "No priority".

**Filter.** The filter field accepts the API filter language verbatim
and shows the server's problem detail inline when the query is invalid
(the server answers 400 for syntax errors; treat 400 and 422 alike).
Pressing `/` focuses it. A "Show finished" toggle controls `done`.

**Finished tasks.** Hidden by default. When shown, `done` and
`canceled` tasks render dimmed, sorted after open tasks inside each
group.

### 4.4 Task detail

Header: display ID, a "Copy ID" button, and a close control. Then the
title (editable in place), a row of single-click selectors (status, priority, type, milestone, parent),
then the body, then Children, Related, and Activity sections, then a
comment box.

**Body editing.** The body is one live Markdown editor, read and written in
the same place: lines away from the cursor show rendered Markdown, the lines
the cursor is on show their source. A "Source" toggle shows the plain
Markdown. `Enter` on the open row (see Shortcuts) focuses it with the cursor
at the end. Escape leaves the field (a second Escape closes the detail).
`2026-11-21-fuda-live-markdown-editor-design.md` has the details and covers
comments too. Edits autosave: debounce 800ms after the last
keystroke, and also on blur, on route change, and on `beforeunload`
(best effort). A small indicator cycles "edited" to "saving" to "saved"
and shows "failed, retry" with a retry action on error. The editor
never loses user input on a failed save.

Markdown images render as links using their alt text, or their URL when the
alt text is empty. Opening a link loads the image in a new tab. This applies
wherever Markdown is rendered, including task bodies, comments and agent text.

**Title** uses the same autosave path as the body. A title wider than
the field scrolls in a marquee so its end can be read, on touch screens
too: it rests at the start, scrolls slowly to the end, rests there, then
jumps back to the start and rests again before the next round. It never
runs backwards. A title that fits does not move. While the field has
focus the marquee stops and the field edits as usual. With
`prefers-reduced-motion: reduce` the title stays still and is clipped
at the right edge.

**Parent** is set through a selector that searches tasks in the same
project by ID or title (uses the search endpoint with `project:` scope).
Children are listed with their status dot and title; clicking one
navigates. "Add child" creates a task with `parent` set and opens it.

**Related** lists relations across projects with their display IDs and
titles, an unlink control, and an "add related" selector that searches
all projects.

**Activity** interleaves comments and activity records in time order,
newest last, with actor, relative time (absolute on hover), and the
change. Comments render Markdown. The comment box is a textarea with
Cmd+Enter to submit; it posts with the configured actor.

**Launch template.** The project's template (the `launch_template` project
setting, edited in project settings and stored on the server, so every browser
and device shows the same text), with `{id}`, `{title}`, and `{url}`
substituted, where `{url}` is the absolute URL of the task's detail route on
the current origin, is the first prompt of Start agent. An empty template means
the server-wide template, else the built-in one (see
`2026-11-10-fuda-launch-template-design.md`). It used to be a
per-browser preference; stored browser values are ignored and not migrated. The
"Copy launch text" button and its `Shift+y` shortcut were removed:
the built-in agent made pasting the text into a terminal unnecessary.

### 4.5 Milestones

Drag and drop is specified in [the polish design](2026-10-25-fuda-polish-design.md).

Ordered list of the project's milestones with a move handle (up/down
buttons in this slice, calling the existing milestone move endpoint; the
handle is visual only), name and description
editable in place, target date as a date picker, open and done task
counts with a thin progress bar, and a "Complete" action that sets
`completed_at` (and "Reopen" that clears it). Completed milestones are
listed in a collapsed section below. Clicking the name navigates to the
task list with `q=milestone:"<name>"`.

### 4.6 Project settings

Three sections, all edited in place:

- **Project**: name, description, prefix. Changing the prefix shows the
  warning from the main design (existing IDs change) and requires
  confirmation.
- **Statuses** (drag and drop is specified in
  [the polish design](2026-10-25-fuda-polish-design.md)): ordered list
  with name, fixed category label, default marker, move up/down (through
  the new move endpoints in 4.16), and delete. Deleting a status in use opens an
  inline picker for `replace_with`; deleting the last `done` or
  `canceled` status is disabled with a tooltip. "Add status" asks for
  name and category.
- **Task types**: same shape as statuses without categories.

Project creation (prefix, name) and archiving live on this screen too;
"New project" is reachable from the rail and the palette.

### 4.7 Keyboard map

Global unless noted. Shortcuts are suppressed while an input, textarea,
or popover has focus, except Escape.

| Key | Action |
|-----|--------|
| `j` / `k`, `↓` / `↑` | Select next / previous row across groups. |
| `Enter` | Open the detail for the selected row. With the detail open, `j`/`k` switch the detail to the newly selected task, and `Enter` again focuses its description (opening the editor if the preview is shown). |
| `Esc` | Close popover, cancel inline edit, leave a detail field, else close detail, else blur filter. |
| `c` | New task at the top of the current group. |
| `e` | Edit the selected row's title in place; with the detail open, focus the detail's title. |
| `r` | With the detail open, focus its comment box. |
| `p`, `s`, `t`, `m` | Open the priority / status / type / milestone popover for the selected row. Inside: `0`-`3` and Backspace for priority, first letters or arrows and Enter elsewhere. |
| `y` | Copy the selected task's display ID. |
| `f` | With the detail open on a wide screen, toggle full screen (4.1). |
| `Shift+s` | Start the selected task in Paseo, or say why it cannot be started. |
| `Alt+↑` / `Alt+↓` | Move the selected task before / after its neighbor in the current group (rank move). `Alt+Shift+↑` / `Alt+Shift+↓` move to top / bottom. |
| `/` | Focus the filter field. |
| `Cmd+K` (`Ctrl+K`) | Command palette (4.8). |
| `Cmd+Shift+K` (`Ctrl+Shift+K`) | Command palette in command mode: `>` already typed, commands only (4.8). |
| `Cmd+B` (`Ctrl+B`) | Hide or show the left rail (wide screens, 4.1). |
| `g` then `p` / `s` / `m` | Group by priority / status / milestone. |
| `h` | Toggle "show finished". |
| `o`, `p`, `Enter` (Merged view) | On the Branches screen's Merged view, `j` / `k` and `↓` / `↑` select the row, `o` marks it OK, `p` marks it Problem and opens its note, `Enter` opens or closes the note of a Problem. After an OK, or after the note panel closes, the selection moves to the next unreviewed row (below first, then above). Mouse and key take the same path. |
| `?` | Show the shortcut overlay. |

Phones have no shortcuts; every action is reachable by tap.

### 4.8 Command palette and search

`Cmd+K` opens a palette with one input. Typing runs
`GET /api/v1/search?q=<text>` (debounced 150ms) across all projects and
lists hits with display ID, highlighted title or snippet, project, and
status. Highlighting relies on the snippet markers from 4.16. Typing a display ID jumps straight to that task on Enter.
Enter opens a hit in its project's task list with the detail pane; Escape
closes.

Task search and commands are separate modes of the same input, so a command
name never drowns in hits of the many tasks that mention it:

- Nothing typed: "Recent tasks", then every command (switch project, new
  task, new project, go to milestones/settings, toggle theme, chats, saved
  filters, Preferences sections), to browse with the arrows or the mouse.
- Text typed: task hits only. No command is listed. When nothing matches, a
  line says so and points at the `>` prefix.
- Text that starts with `>`: commands only, filtered by the text after the
  `>`. No search request is sent, so Enter runs the first command at once.

How the owner uses it: to find a task, press `Cmd+K` (or Search in the Rail)
and type words or a display ID. To run a command by name, press
`Cmd+Shift+K`, which opens the palette with `>` already typed, and type part
of the command name ("new pro"), then Enter. On a phone, tap Search and type
`>` first. If words were typed before the owner remembers they wanted a
command, `Cmd+Shift+K` inside the palette puts `>` in front of the text;
pressed again in command mode it closes the palette, like `Cmd+K`.

The filter field on the task list is a different thing: it filters the
current project's list in place and does not open the palette.

### 4.9 Phone

Single column. The list row wraps to two lines (title first, then ID,
richness bar, chips). Tapping a row opens the detail page; the detail
offers the same selectors and the comment box, body editing through the
same textarea, and "Copy ID" in the header. Creating a task uses the
floating button and a one-field sheet. Toasts sit above the floating
button, as snackbars do in Material, so one that stays until dismissed
never covers it. Milestones and settings are reachable from the project
menu and reuse their wide layouts in one column. Nothing is read-only on
the phone, but no effort goes into phone-specific editing ergonomics
beyond "it works."

The top bar can sit at the bottom edge instead, where a thumb reaches it
(Preferences, "This browser", "Phone bar position"; kept per browser, top by
default, ignored at 768px and wider). Only the position changes: the contents
and their order stay, the project menu opens upward, and the detail header,
the floating buttons, toasts and the conversation dock make room for the bar
through the `--bar-top`, `--bar-bottom` and `--safe-bottom` variables that
`AppLayout.module.css` sets on the shell.

The top bar starts with the history buttons (4.1), then the project menu,
whichever edge the bar is on.

Nothing on a phone may make the page wider than the screen. A mobile browser
widens (and lengthens) the layout viewport to fit such content, and the bar and
the detail header, both sticky, then hold to that larger box and leave the
screen. Rows with many parts wrap, and the main area clips what still sticks
out.

Tablet (768–1023px): the icon rail stays; an open task replaces the list
area and its close control returns to the list. The side-by-side pane
needs the 1024px breakpoint.

Below 1024px the page itself scrolls. The detail page opens at its top,
and closing it (back, close or Escape) returns the list to where it was
scrolled before the task was opened.

### 4.10 Speed and reliability

This section exists because of the anti-goals.

- **Optimistic updates** for every single-field change (priority,
  status, type, milestone, parent, title, rank moves, milestone
  completion). The UI applies the change to the cached list immediately,
  sends the request, and on success replaces the cached item with the
  returned resource. On failure it reverts and shows a toast with the
  problem detail and a retry action.
- **Autosave with status** for body and title as described in 4.4.
  Pending saves are flushed before navigation.
- **No blocking spinners.** Navigation between projects and screens
  renders cached data immediately and refreshes in the background
  (stale-while-revalidate through the query cache). First load of a
  project shows a lightweight skeleton for at most the list area.
  Every part of a screen that waits for its first data shows the skeleton,
  never a blank area. Its bars stand out from the background in both themes
  and pulse slowly (they stay still with `prefers-reduced-motion`). While it
  shows, there is no empty or error text. A first load that failed for good
  shows an error in its place. The Agent tab adds "Loading conversation…"
  above the bars, and its toolbar and input do not wait for them.
- **Refetch on focus** and after any mutation of the project's tasks,
  so edits made by agents through the API show up when the owner comes
  back to the tab. Polling every 30 seconds while the tab is visible as
  a cheap substitute for push; this can be replaced by SSE in a later
  slice. An open task detail polls every 10 seconds, so a session started
  from another client shows up in it. A detail without `?tab` then moves to
  the Agent tab, unless the owner has already put the focus in its Detail
  tab: the Agent tab then only appears next to it.
- **Conflicts.** `PATCH /tasks/{id}` already supports optional
  compare-and-set through `expected_updated_at`; this slice does not use
  it and lets the last write win. That is acceptable: one human, agents
  writing mostly comments. The UI
  mitigates the one realistic case (owner edits a body while an agent
  patched it) by refetching the task when the detail opens and by not
  overwriting a textarea the user is typing in with a background
  refresh; the refreshed body is applied only when the textarea is not
  dirty. Turning compare-and-set on in the UI is left to a later slice.
- **Budget.** Initial JS under 250KB gzipped. List render of 300 rows
  under one frame on a MacBook; virtualization is not needed at this
  scale and is explicitly not added.

### 4.11 PWA and offline

- `vite-plugin-pwa` in `generateSW` mode with a web manifest (name
  "fuda", standalone display, theme colors for both schemes, maskable
  icon).
- Precache the app shell. Runtime caching for `GET /api/v1/*` is
  network-first with a 3 second timeout, limited to 200 entries and 7
  days. It is not stale-while-revalidate because the refetch after a
  write must see fresh data and React Query never sees a background
  update. The service worker never caches or queues writes. Task writes
  made offline are queued by the page instead (see
  [the offline write queue design](2026-11-08-fuda-offline-write-queue-design.md)).
- An offline indicator appears in the top bar when `navigator.onLine`
  is false or a request fails with a network error. In that state
  writes that are not queued are disabled in the UI with a tooltip
  "offline", and any attempted one fails fast with a toast. Task edits,
  moves, task creation and comments are queued instead and the badge
  shows how many wait.
- A read the service worker answered from its cache only because the
  network took longer than the timeout is slow, not offline (over
  Tailscale from a phone the first requests after opening the app often
  take longer than 3 seconds). The worker reports how the late network
  answer ended; on success the UI marks itself online and refetches, on
  failure it shows the offline indicator. The refetch happens once per late
  answer: late answers to the refetch itself, and to requests of other tabs,
  do not start another one. Otherwise an idle page would keep refetching
  everything for as long as the server is slow.
- The service worker is registered only in secure contexts; on plain
  `http://127.0.0.1` in development the app runs without it.

### 4.12 Authentication

If the server has a bearer token configured, API calls return 401. The
UI then shows a token prompt, stores the token in `localStorage`, and
retries. The token is sent as `Authorization: Bearer <token>` on every
API request and never appears in URLs. A "Forget token" action lives in
Preferences. Without a token configured, the prompt never appears.

### 4.13 Preferences (client side)

Stored in `localStorage`, edited at `/preferences`:

- Actor name sent as `X-Milepost-Actor` (default `owner`).
- Theme: system / light / dark (default system).
- Palette: Default, Catppuccin (Latte / Mocha), Catppuccin Frappé
  (Latte / Frappé), Catppuccin Macchiato (Latte / Macchiato), Nord (dark
  only), Solarized (light / dark), gruvbox (light / dark, medium
  contrast), gruvbox hard and gruvbox soft (light / dark at that
  contrast), Tokyo Night (Day / Night), Tokyo Night Storm (Day / Storm),
  Tokyo Night Moon (Day / Moon) or Dracula (dark only); default Default.
  A flavor of a theme is a palette of its own, listed right after the
  theme's base palette, and keeps the theme's variant for the other mode,
  so "system" stays in the theme when the OS switches. The
  theme picks the light or dark variant, and "system" switches it when
  the OS does. A palette without a variant for the current mode shows the
  Default colors of that mode. The palettes ship with the app
  (`web/src/lib/palettes.ts`) and set every color token of `tokens.css`
  as inline custom properties on `<html>`; Default removes them. The
  `theme-color` meta follows the palette's `--bg`. Theme and palette are
  applied before the first render, so a reload does not flash the
  default colors. "Toggle theme" in the command palette cycles the theme
  only.
- Imported palettes: below the Palette select, an https URL of a base16
  scheme (the tinted-theming YAML, or the older flat format with
  `scheme:` and bare hex values) can be imported. A `github.com/.../blob/`
  URL is read from `raw.githubusercontent.com`. The browser fetches the
  file itself, so the host must allow cross-origin requests. base24
  schemes import too: keys past `base0F` are ignored. The scheme has one
  variant: its `variant: light|dark` when present, otherwise light when
  the relative luminance of `base00` is above 0.179 (where black and
  white text contrast equally). The 16 colors are stored in the
  preferences, not the file, and mapped to the tokens on every apply, so
  an imported palette works offline and after a reload without fetching
  again. The mapping follows the base16 styling guideline: `bg`,
  `bg-raised`, `border` are base00, base01, base02; `fg`, `fg-muted`,
  `fg-faint` are base05, base04, base03; `accent` base0D, `danger`
  base08; `p0` to `p3` base08, base09, base0D, base04 and `p-none`
  base03; `ok`, `warn`, `merged` base0B, base0A, base0E; `hl-keyword`,
  `hl-string`, `hl-number`, `hl-comment`, `hl-title`, `hl-attr` base0E,
  base0B, base09, base03, base0D, base0A; `lane-4` to `lane-6` base0E,
  base0F, base0C. The overlay and diff backgrounds use the same recipe
  as the bundled palettes. The select lists bundled and imported
  palettes in two groups, and an import selects the new palette.
  Importing the same URL again replaces its entry. Each imported
  palette is listed with its variant and a Remove button, inside an
  "Imported palettes (N)" section that starts folded so many imports do
  not stretch the screen. A row is highlighted on hover and focus, so
  the Remove button at its far end reads as part of that name. Removing
  the selected one goes back to Default. A URL that is not https, a failed
  request, a non-2xx answer or a file without the 16 colors shows an
  error with Retry and changes nothing.
- Scheme list: "Browse tinted-theming schemes" above the URL field
  lists the files in `base16/` and `base24/` of
  `tinted-theming/schemes` (branch `spec-0.11`), read from the GitHub
  contents API (`api.github.com/repos/tinted-theming/schemes/contents/<dir>?ref=spec-0.11`,
  which allows cross-origin requests). Unauthenticated, that API allows
  60 requests an hour per IP, so the two lists are fetched when the
  browser is first opened and kept in memory for the rest of the page
  session; only a failed load is fetched again. A search field filters
  the list by file name: case-insensitive, every space-separated word
  must appear. Every match is listed in a scrolling box, with the
  count below it. Enter in the search field imports the first match. Picking a scheme
  imports its `raw.githubusercontent.com` URL through the same path as
  a typed URL, so its id is that raw URL and it is selected right away
  (the page itself is the preview; Remove undoes it). Each entry shows
  a swatch of base00, base05, base08, base0A, base0B, base0D and base0E.
  Its file is read from `raw.githubusercontent.com`, which the API's
  rate limit does not count, only once the entry scrolls into view,
  and kept in memory for the page session; a file that fails shows no
  swatch. A failed list (including the 403 of the rate limit) shows an
  error with Retry, and the URL field keeps working.
- Fonts: a text font, a monospace font and a base font size. The two
  fonts are free text, a comma-separated list of family names (empty
  means the system stack in `tokens.css`). The size is a base in px
  (default 14, 10 to 24). They are applied as the CSS custom properties
  `--font-sans`, `--font-mono` and `--font-scale` (size / 14) on `<html>`.
  Every `font-family` in a CSS Module reads the tokens and every
  `font-size` is written `calc(Npx * var(--font-scale))`, so the whole UI
  scales with the base size. Each font can also have an optional
  stylesheet URL (https only, for example a Google Fonts link), loaded as
  a `<link>` in the head 500 ms after the last keystroke. A stylesheet
  that fails to load shows an error and the system font is used. See
  `2026-11-03-fuda-web-fonts-design.md`.
- Refine completion notifications: on / off (default off, refine
  design 4.1).
- Agent notifications: on / off (default off, agent notifications
  design 3.4).
- Left rail hidden: yes / no (default no, 4.1). Toggled from the rail
  and `Cmd+B`, not from `/preferences`.
- Detail full screen: on / off (default off, 4.1). Toggled from the detail
  header and `f`, not from `/preferences`.

These are per browser on purpose; there is no server-side user record. They
can be saved to a file and read back, without the token
(`2026-12-28-milepost-preferences-export-design.md`).

`/preferences` has two sections, the browser one first because its items
are the ones touched day to day:

- **This browser** (h2): the items above, with a line saying they are kept
  in this browser only and other devices keep their own.
- **Server** (h2): settings stored on the server and shared by every
  device, with a line saying so. Their items are grouped by feature under
  h3 headings: Refine (model, check model, auto start delay and limit),
  Agent (defaults, resume after the usage limit, auto start) and Pull
  requests (watch time). Each item keeps its own way of saving (a Save
  button per form, or on change for a switch), so the heading level and
  the intro line, not the buttons, tell where a setting lives.

### 4.14 Stack and libraries (builder's defaults, chosen by the designer)

The owner asked for a standard setup. These are the choices; the plan
pins exact versions.

- **React 19 + TypeScript + Vite**, `pnpm` for packages, Node pinned in
  `.mise.toml`.
- **Routing:** TanStack Router with file-based routes and typed search
  params. The task list's `group`, `q`, `done` are validated search
  params.
- **Server state:** TanStack Query. One query per project list, per
  task detail, per lookup collection. Mutations implement the optimistic
  pattern from 4.10 via `onMutate`/`onError`/`onSettled`.
- **API client:** `openapi-typescript` generates `web/src/api/schema.d.ts`;
  `openapi-fetch` makes the typed calls. The OpenAPI document is written
  without a running server by a small generator under `tools/` that
  builds the Huma API with a nil store and dumps `api.OpenAPI()` to
  `web/openapi.json` (both files committed). `make openapi` runs the
  generator and then `openapi-typescript`; `make ci` runs it and fails
  on a dirty tree. No hand-written request or response types. (Designer's
  call: no `fuda openapi` subcommand, to keep the CLI surface fixed.)
- **Styling:** plain CSS with CSS Modules and custom property tokens in
  `web/src/styles/tokens.css`. No Tailwind, no component kit. Radix
  Primitives for popover, dropdown menu, dialog, and tooltip only, for
  focus management and accessibility.
  Choices, dates and times use the app's own controls (`Select`,
  `DatePicker`, `TimePicker` in `web/src/components/`), not `<select>` or
  `<input type="date|time">`: the browser's popups can only follow light or
  dark, not the palette or the fonts. They open as a popover on a desktop
  and as a bottom sheet on a phone. `global.css` gives checkboxes and radios
  the accent color and unstyled text fields a token-based baseline.
- **Markdown:** `react-markdown` with `remark-gfm` for rendering; a
  plain auto-growing `textarea` for editing.
- **Keyboard:** a small in-house hook that handles single keys, chords
  (`g p`), and modifier combos, with a context stack so popovers and
  inputs suppress list shortcuts. No external hotkey library.
- **Icons:** `lucide-react`.
- **PWA:** `vite-plugin-pwa`.
- **Testing:** Vitest + Testing Library with MSW for API mocking in
  component tests; Playwright (Chromium only) for a handful of
  end-to-end flows against a real `fuda server run` on a temporary data
  dir. The e2e suite runs in GitHub Actions as its own job after the
  build job, using the built binary, and blocks merge like the other
  jobs; locally it is `make web-e2e`, separate from `make ci`'s unit
  tests. Keep it to five flows or fewer so the job stays under five
  minutes. Go tests cover the embed wiring and SPA fallback with an
  in-memory `fs.FS`. (Designer's call; the owner can demote e2e to
  local-only if it proves flaky.)
- **Lint/format:** ESLint (typescript-eslint, react-hooks) and Prettier,
  run by `make lint` alongside golangci-lint.

### 4.15 Build, embed, and development workflow

- Source in `web/`. `pnpm build` writes `web/dist/`.
- A Go package `internal/webui` embeds the built assets with
  `//go:embed all:dist`. Vite's `outDir` is set to
  `../internal/webui/dist` so the files land directly inside that package
  (Go embed cannot follow symlinks or reach outside the package
  directory). `internal/webui/dist/.gitkeep` is committed
  and the rest of that directory is ignored, so `go build` succeeds on
  a fresh clone (serving an empty UI) and `make build` produces the real
  thing. `webui.FS()` returns the `dist` sub-filesystem; `fuda server
  run` passes it as `Options.Static`.
- `make build` depends on a new `make web` target that runs
  `pnpm install --frozen-lockfile` and `pnpm build`. `make ci` adds
  `make web-lint web-test`. GitHub Actions gains a pnpm/Node setup step.
- Development: `pnpm dev` runs Vite on `127.0.0.1:5173` with a proxy
  for `/api` and `/mcp` to `127.0.0.1:3832`, against
  `FUDA_DATA_DIR=$(mktemp -d) ./bin/fuda server run`. A `make seed`
  target runs a shell script that drives the `fuda` CLI over HTTP
  (never the database directly) to fill a throwaway server with two
  projects and a few dozen tasks so the list has something to show.
- The service worker is disabled in `pnpm dev`.

### 4.16 Server changes required by this slice

Small, additive, each with tests, and each kept inside the existing
layering (store rule in a transaction, handler maps):

1. Wire `internal/webui` into `fuda server run` as `Options.Static`.
   Serve `/manifest.webmanifest` with `application/manifest+json`, and
   send `Cache-Control: no-cache` for `index.html` and `sw.js` so a new
   deploy is picked up on the next load (hashed assets stay cacheable).
   Verify the fallback handler does not rewrite those files to
   `index.html`.
2. `GET /api/v1/projects` gains `open_task_count` per project (tasks
   whose status category is not `done`/`canceled`), for the rail.
3. `GET /api/v1/projects/{prefix}/milestones` gains `open_task_count`
   and `done_task_count` per milestone (done counts `done` only;
   `canceled` tasks count toward neither).
   For 2 and 3, return list-only summary types (`ProjectSummary`,
   `MilestoneSummary`, embedding the base type plus the counts) from the
   list handlers. Do not add the counts to `model.Project` or
   `model.Milestone`: those types are part of the export snapshot and of
   single-resource responses where the counts would be absent or wrong.
4. `POST /api/v1/statuses/{id}/move` and
   `POST /api/v1/task-types/{id}/move` with the same body as the task
   and milestone move endpoints (`before`, `after`, `position`), so the
   settings screen can reorder them. Statuses and types already carry a
   `rank`; only the endpoint and store rule are missing. No CLI or MCP
   counterpart: the CLI has no status or type management today and the
   UI is the only consumer.
5. Search snippets currently mark matches with FTS5's default `[` and
   `]`, which collide with Markdown and titles like `[WIP]`. Change the
   markers to the control characters `\x02` and `\x03` in
   `GET /api/v1/search` (and `search_tasks` output in MCP and the CLI,
   which should strip them). The UI splits on them to render highlights.
6. CORS is not needed because the UI is same-origin in production and
   proxied in development. Do not add it.

Nothing else on the server changes. The CLI and MCP tools are untouched
except for stripping the new snippet markers. If the builder finds that
the list
needs a field the API does not provide, the fix is a server change in
this spirit, not a client-side workaround that calls detail endpoints
in a loop.

### 4.17 Amendments to the main design

Section 4.9 of the main design said the list is grouped by status by
default. This document changes the default to priority, because the
morning triage scans by urgency. Status grouping remains available and
equal in capability. Section 4.9 has been amended with a pointer here.

Two things the implementation already does that section 4.6 of the main
design does not spell out, recorded here so the planner does not treat
them as new work: task creation accepts `position: top | bottom`, and
project-scoped collections are addressed by prefix
(`/api/v1/projects/{prefix}/milestones`, `.../statuses`,
`.../task-types`).

## 5. Left to the builder

- Exact breakpoints, spacing scale, and type scale beyond the figures
  given.
- Toast and skeleton components.
- The exact `localStorage` keys and their migration if they change.
- How the popover selectors render on phones (sheet or popover).
- Playwright flow selection beyond: open project, create task, change
  priority via keyboard, edit body and see "saved", copy ID.
- Seed data contents.
- Icon artwork for the PWA (a simple glyph is fine).

## 6. Out of scope reminders for the planner

Do not plan these even though they are near: drag and drop, agent
launch button, offline write queue, SSE, compare-and-set headers,
readiness labels by LLM, templates, multi-select, bulk edit, saved
filters, cross-project task list, i18n.
