# milepost Web UI guide

This guide says what each screen of the web UI is for and how to use it. It
describes the behavior of the running version. For config file keys see the
configuration reference, for install and deployment see the deployment guide.

Open a screen from the Rail (the sidebar, an icon strip on narrow screens) or
from the command palette. The palette is the search box that lists commands such
as "New task", "Go to Labels", "Show branch status", "Merged" and "Ask about
milepost". Opened with nothing typed, it lists the last five tasks you opened
(across projects) under "Recent tasks", newest first, so you can go back to one.
Typing replaces them with task search results only. To run a command by name,
type `>` first ("> new pro") so the palette lists only the matching commands,
then press Enter. `Cmd+Shift+K` (`Ctrl+Shift+K`) opens the palette with `>`
already typed. Most screens belong to one project: pick the project in the Rail
first.

To switch projects, click the project button at the top of the Rail (under the
milepost name). It names the current project, and a number on it counts the
sessions that need you in the other projects. The menu it opens lists every
project, the inbox first, with its Needs you count and open task count. Hover a
row for its unreviewed merges and pending Refine suggestions. Click a row, or
use the arrow keys and Enter, to open that project's tasks. Escape closes the
menu without switching. Because the projects sit in this menu, the sections
under it (Tasks to Settings) and the Rail footer stay visible however many
projects there are. On the icon rail the button shows only the project's prefix
and the count. Preferences belongs to no project, so while it is open the Rail
keeps the project you opened last, with its sections, and one click on Tasks
takes you back.

## Tasks

The default screen of a project. It is a flat list with one row per task,
grouped by priority, status or milestone. A row shows the task ID, title,
priority, status, type and label chips. Click a row to open the detail, where
you edit the fields, read comments and linked pull requests, and use the
Detail, Agent and Ask tabs. Children and related tasks appear in the detail,
not in the list.

- Reading a row: the task ID is drawn as a small rounded box, the
  project prefix muted and the number in full color. Everywhere a task ID
  appears (list, detail header, children, related tasks, search pickers, the
  palette and the indicators) it has this look, and copying it still gives the
  plain ID such as `MOD-23`. Rows with priority P0, P1 or P2 have a 3px stripe
  at the left edge in the priority color. P3 and no priority have none, and the
  priority text stays next to the title. The status mark is a 12px disc: a
  play triangle for Todo, amber for In Progress, a ring with pause bars for
  Waiting, a strike for Canceled and a check for Done.
- Count: the toolbar shows how many tasks are listed ("12 tasks"). While
  "Show finished" is off and finished tasks are hidden it adds "40 finished
  hidden", and clicking that turns "Show finished" on. A filter that decides
  about finished tasks (`category:`, `status:`) shows no hidden count. With an
  AI search on it reads "N AI picks".
- Empty list: the list says why it is empty. With a filter it reads "No tasks
  match this filter." and offers "Clear filter". When finished tasks are only
  hidden it offers "Show finished (N)", and with no tasks at all it reads "No
  tasks yet." with a hint to press `c` (a "New task" button on a phone). With
  an AI search on, "Close AI search" is offered.
- Filter: type in the filter box (`/` focuses it). Clicking a label chip filters
  by that label. The keys are `project`, `status`, `category`, `type`,
  `priority`, `milestone`, `parent`, `label`, `pr`, `branch`, `open` and
  `blocked`, written as `key:value` (a `-` before the key excludes). Typing the
  start of a key shows a list of keys, and after `label:`, `status:`, `type:`,
  `milestone:`, `priority:`, `category:`, `open:` or `blocked:` a list of
  values (this project's names, or the fixed values). Pick one by click or
  tap, with ↑ ↓ and Enter, or with Tab for the first value. A name with a space is
  inserted in quotes. `Esc` closes the list first.
- Saved filters: with a query in the filter box, press "Save filter", type a
  name and press Save. The filter becomes a chip in the row under the toolbar.
  A chip applies its query, and the palette offers it as "Filter: name". Edit in
  that row renames or deletes chips. Saved filters are shared by every project.
- AI search: for a condition the filter keys cannot express (for example "what
  can I hand to an agent without a manual step"), press "AI search" (the sparkle
  button after the filter box). Write the condition in plain words and press
  Search. It uses the Refine AI and can take a minute. While it runs the row
  shows "Searching…" with a turning mark. Meanwhile the list stays
  as it was, and closing the row does not stop the run. When it is done:
  - The AI's filter goes into the filter box, where you can edit it.
  - "Filter" means the whole condition became that filter, so the same list
    comes back every time.
  - "AI picked" means the filter could not say everything. The row shows what
    the AI judged by reading the tasks, the list shows only the tasks it picked,
    and each one has the AI's reason under its title. Running it again can give
    a different result.
  - To hand the picked tasks to agents, tick them and use "Start agents" in the
    bulk edit bar (see "Bulk edit" below).
  - On failure the row shows the reason and "Search again".
  - The search stays until you close the row (×): leave for another screen
    and come back to the project's Tasks, and it is still there with its
    filter. A row you opened but did not search with closes when you move to
    another project.

  Save in the row, with a name, makes the search a chip marked with the sparkle.
  A "Filter" chip applies its filter at once. An "AI picked" chip, and its
  "Filter: name" in the palette, run the AI again (the tooltip says so).
  Close (×) hides the row and drops the picks, leaving the filter box as it is.
  The search only reads the open project's tasks: it does not change tasks or
  start agents. Every run is recorded on the server.
- Related tasks: in the task detail, choose Add in Related, then choose Related,
  Prerequisite, Dependent or Original. Search for a task and select it to link
  it. Cancel closes the search. Find duplicates starts a separate scan for
  possible duplicates and is unavailable while a scan is running.
- Pull requests: agents link their PRs themselves. To link one by hand (an
  agent forgot, or you made the PR yourself), choose Add in Pull requests in
  the task detail. Paste the PR URL (it must end in `/pull/<number>`), type
  the branch if you want it shown, and press Link or Enter. The PR appears in
  the list and its GitHub status follows a moment later. A URL that is not a
  pull request is refused with a toast and the form keeps what you typed.
  Cancel or `Esc` closes the form. The × on a row removes a PR after a
  confirmation.
- Create: `c`, or "New task" in the palette. It also works without a connection
  (see "Working offline" below).
- Keyboard shortcuts: `?`, or "Keyboard shortcuts" in the palette, opens the
  list of every key. `Esc` closes it.
- Reorder: drag a row. Dropping it into another group changes its priority,
  status or milestone. On a touch screen a grip handle appears for dragging.
- Undo: changing the priority, status, type, milestone, labels or parent of a task (the
  `p`, `s`, `t`, `m`, `l` keys, a drop into another group, or the detail fields) shows a
  toast with "Undo" for 10 seconds. It writes the old values back, but not the
  old position, and is refused if the task changed elsewhere in the meantime.
  Only the latest change can be undone. A bulk edit shows "Undo" too: it puts
  back every task that was changed, and names the tasks it could not.
- Bulk edit: tick rows with the checkbox at the start of a row (it shows on
  hover, and always on a touch screen), with `x` on the current row, or with
  Shift+click to tick every row from the last ticked one. Once two or more rows
  are ticked, a bar appears over the list with Priority, Status, Type,
  Milestone and Labels. The keys `p`, `s`, `t`, `m` and `l` open the same
  choices. The change is sent as one update per task, so a task that fails (for
  example a conflict) is named in a message while the others keep the change.
  Labels are added to all or removed from all, never replaced, because each task
  has its own. Titles (`e`) are edited one task at a time. `Esc` or "Clear
  selection" unticks everything.
- Start agents on the ticked tasks: "Start agents" in the bar, or `Shift+A` with
  two or more rows ticked (with fewer, `Shift+A` still starts one agent on the
  current row). It works on any ticked rows, for example the tasks an AI search
  picked. One dialog lists the tasks and asks for Backend, Model, Effort and
  Mode once. Each task's prompt is built from the project's Launch template and
  its work kinds, and every agent starts from the default branch. The limit is
  "At most N agents working at once" in Preferences (Agent auto start): the
  dialog starts as many tasks as there are free slots (N minus the sessions
  starting or running), in list order, and strikes out the others. When the
  runner in the "Runner" field has a limit of its own ("Runners" in Preferences)
  with fewer free slots, that one decides. There is no
  queue: a message names the tasks that did not start, and auto start picks them
  up later only when they are in a todo status in a project with auto start on,
  inside a window. A task that fails (for example one that already has a live
  session) is named while the others start. Started tasks are unticked and the
  others stay ticked. Waiting tasks are counted in the dialog and move to in
  progress when started.
- Finished tasks are hidden. `h` shows or hides them.
- The full key list is under "Keyboard shortcuts" below.

### Working offline

Without a connection to the server the top bar (the Rail on a wide screen) shows
"Offline". You can still create tasks, edit their fields, move them and write
comments. These changes are kept on the device, also when you reload or close
the app, and are sent in order once the server answers again.

On phones, the offline badge shows a crossed-out Wi-Fi icon. The queue badge
shows an upload icon and count, or a warning triangle and the count needing
attention. Tap the queue badge to review changes. Desktop badges keep their text.

- A task you create offline shows at the top of its project's list, marked "Not
  sent". This includes child tasks and tasks from "Add to inbox", which show in
  the Inbox's list. A filter does not hide it. It has no ID yet, so it cannot be
  opened, edited, moved or ticked, and the task count leaves it out.
- The "N queued" badge next to "Offline" counts all waiting changes. Click it, or
  an unsent task, to open "Queued changes": it lists them, "Send now" tries at
  once, and Discard drops one after a confirmation.
- When the connection is back there is nothing to do. The changes are sent
  within seconds, and an unsent task is replaced by the real one, in its normal
  place in the list.
- If the server refuses a new task, its row says "Failed" and the badge says "1
  needs attention". Open it to read the reason, then press Retry or Discard.
- If a task you edited offline was changed elsewhere meanwhile, "Queued changes"
  shows both versions: choose "Use mine" or "Use the server's".
- Images, labels, milestones, settings and agent actions need a connection.

## Keyboard shortcuts

| Key | Action |
| --- | --- |
| `j` / `k` | Next / previous task |
| `Enter` / `Esc` | Open / close the detail |
| `c` | Create a task in the current group |
| `p`, `s`, `t`, `m`, `e` | Edit priority, status, type, milestone, title |
| `x` | Tick or untick the current row for a bulk edit. With two or more rows ticked, `p` `s` `t` `m` `l` change all of them. `Esc` clears the ticks |
| `h` | Show or hide finished tasks |
| `/` | Focus the filter |
| `y` | Copy the task ID |
| `r` | Focus the comment box of the open task |
| `l` | Open the label picker of the open task |
| `f` | Toggle full screen for the open task (wide screens) |
| `Alt+↑` / `Alt+↓` | Move the task before / after its neighbor (`Alt+Shift` moves to top / bottom) |
| `Shift+Q` | Ask about the current project (a new chat) |
| `Cmd/Ctrl+K` | Command palette (empty, it lists your recently opened tasks) |
| `Cmd/Ctrl+B` | Hide or show the left rail (wide screens) |
| `?` | Show the keyboard shortcuts (also "Keyboard shortcuts" in the palette) |
| `Shift+A` | Start an agent on the task (on every ticked task when two or more rows are ticked) |
| `a` | Switch between the Detail and Agent tabs of the open task |
| `q` | Switch between the Detail and Ask tabs of the open task |
| Drag a row | Reorder, or drop into another group to change its priority, status, or milestone |

## Milestones

Lists the project's milestones with their progress counts. Create, rename, set
a target date, complete or reopen a milestone here. A milestone row opens the
task list filtered to that milestone.

## Labels

Lists the project's labels with task counts. Edit a label's name, recolor it or
delete it. Each row links to the task list filtered by that label. Labels
are attached to tasks from the Labels field of the task detail. Agents can add
and remove existing labels through MCP and the CLI too (`list_labels`,
`update_task`, `milepost task update --add-label`), so a label may appear on a task
without anyone opening it here. Agents do not create labels.

## Schedules

A schedule creates a task on a rhythm, such as a weekly review. It pairs a
template task with a cron expression (five fields: minute, hour, day of month,
month, day of week, in the server's local time). Each time the expression
comes due, the server creates a new task copied from the template. In the title
and body, `{date}` becomes the date of that run. You can pick the status of the
created tasks, disable a schedule, and set "skip if open" so no new task is
made while the previous one is still open. Templates do not appear in the task
list. Open them from this screen.

## Branches

Shows the git branches of the project's repository next to the tasks that own
them. It has three views, switched with the "List", "Graph" and "Merged"
buttons at the top (`?view=graph` and `?view=merged` in the URL). The Rail and
the palette ("Show branch status", "Merged") open it. A project without a
repository path has no data here.

### List

One row per branch other than `main`, newest first, with the tip commit, the
task it belongs to ("No task" when none recorded it), the base branch it was cut
from, and whether it is merged. A branch that was merged and deleted stays
visible while a task recorded it. More rows load as you scroll. A merged
branch also shows its review mark ("OK", "Problem", "Owner merged" or "Not reviewed"), which
links to its row in the Merged view. "Owner merged" means you merged it with
Merge or Merge and finish, so it needs no review.

### Graph

The commit graph, like a git client: branches and merges as lanes, branch
names and tags as labels on commits. "Load older" reads 300 more commits.
Squash and rebase merges look like a branch that stops at its tip.

### Merged

The Merged view is for looking at what was merged after the fact, instead of
reviewing every change before it merges. It lists only what you did not look at
yourself: merges you made with "Merge" or "Merge and finish" were checked before
they went in, so they are left out of the list and of the Unreviewed merges
badge. What remains is auto-merged changes, merges an agent made on its own
(outside Merge and finish), and merges made outside milepost. Open it from "Merged" in the Rail or
the palette, or the "Merged" button of Branches. Use it once a day.
A project that commits to main outside milepost can turn it off: untick "Review
merges in the Merged view" in its settings (or `milepost project update --merged-review=false`).
The Merged entries and the Unreviewed merges badge then disappear for that
project. Marks already written stay in the database.

The badge on a project row in the Rail and the phone project menu counts only
what blocks work: sessions that wait for you. Unreviewed merges and pending
Refine suggestions are not added to it, because leaving them does not block
anything. Their counts show on the Merged and Refine entries of the current
project, and in the Rail tooltip of every project row ("Unreviewed: N",
"Pending: N").
The server reads the merges of a project at most once a minute, so a new merge
can take up to a minute to show in the count. A mark changes it at once.

1. Pick the days to look at: "Today", "Yesterday", "Last 7 days" (the default,
   the same period the unreviewed badge counts), or "Pick date" for one day. A range of several days is grouped under a date
   heading.
2. Read the rows. There is one row per merge commit on `main` (so squash and
   rebase merges are not listed). Each row shows the merge time, the task
   ("No task" when none matches), the branch or pull request number, the short
   commit hash (click it to copy the full hash) with the merge subject, the diff
   size (for example `12 files +340 -58`) and chips for the kind of files
   changed. The instruction chip is highlighted: it means files that tell agents
   what to do changed. Riskiest rows come first: instruction file changes, then
   merges with no task, then bigger diffs, then anything that is not docs only.
   Under each row a "Check:" line says why it needs a look (auto-merged, merged
   outside Merge and finish, no task, changes agent instructions with the
   files). "Show owner-merged" lists the merges you made yourself too, with an
   "owner-merged" chip, and they still do not count as unreviewed. Merges made
   before milepost started recording owner merges show up as outside Merge and
   finish.
3. Mark each row with "OK" or "Problem". The mark is saved per merge commit and
   can be undone. "Hide reviewed" is on when you open the view, so
   the list shows only what is left to do (uncheck it to see reviewed rows,
   dimmed, in their place). A row the gated auto-merge made has an
   "auto-merged" chip, and "Auto-merged only" shows just those rows, so you can
   check what merged without you first. Both switches can be on together.
4. "Problem" opens a panel with a note field ("What went wrong") and three
   buttons:
   - "Create prevention task" opens the new task form in the same project with a
     drafted title, body and a relation to the original task. Nothing is
     created until you save the form. The idea is to fix a problem that keeps
     happening in the environment (a lint rule, a test, an instruction), not in
     the one change.
   - "Copy revert command" copies `git revert -m 1 <sha>`. milepost does not run it,
     you or an agent does.
   - "Mark only" saves the mark and closes the panel. Use it for a one-off
     problem that needs no task.

A mark does not change the task. A "Problem" mark does not reopen it.

To correct a mark later, start from the task. The Branches section of the task
detail (and the List view above) shows the mark of each merged branch, with the
note as a tooltip. Click it to open the Merged view on the day of that merge
(`?view=merged&sha=<merge commit>`) with the row selected. The row stays listed
even when "Hide reviewed" is on, so "OK", "Problem" and "Clear mark" work on it
as usual. Marks are changed only there, and the task detail shows the new mark
when you go back.

## Ask

A chat with a Claude Code agent about the project's tasks and repository. It is
reached from "Ask" in the Rail, the speech bubble on the phone, "Ask about
this project" in the palette, or `Shift+Q`. The list shows your chats, which
you can rename or delete. The search box above the list narrows it as you type
and matches a chat's title, its task ID (title and task ID also offline) or the
text of its conversation, done chats included. A message to a stopped chat resumes it. The agent
cannot edit files. A Claude Code chat runs in the `auto` permission mode, so
read-only commands run without asking you. Deleting tasks or comments, and a
shell command that Claude Code's checker does not let through, ask for
approval in a card. In every conversation (chats, a task's Agent and Ask
tabs), an answer you gave to an agent's question stays as your own message
bubble with the question's header above it, so you can find what you said. An
approval stays a quiet line next to the tool call. The Ask tab of a task detail (`q`) is a chat about that
one task. Each row of Open questions and Ask during work has an "Ask" button that opens it with
that question: the agent explains, compares options and recommends, and writes
your answer into the blank once you decide. A task with the `decision` work kind
(Preferences, Work kinds) gets the same behavior from Start agent: no code or pull
request, the decision goes into a comment and the summary. Automatic starts skip
such a task, because the agent would only wait for you. In a project without a repository (the inbox, say), a task's Ask tab can also turn the task into a project of its own: say so in the chat, pick one of the three names the agent proposes, and confirm. The agent creates the project with a local repository and Refine and Agent auto start on, moves the task there and registers one task that builds a first version. Once that runs, it asks whether to go on before splitting the work (configuration reference, "Launching a project from an idea"). The kind's "Leave out of
automatic starts" checkbox controls that, and Start agent still works. When an answer arrives you are notified and the chat counts as
waiting for you (the Ask badge in the Rail, the bell list, the app icon badge)
until you mark it done or send the next message, so a question you walked away
from is not forgotten. The question form and the message box (here and in a
task's Agent tab) have a "Dictate" button next to "Attach" in browsers with
speech recognition, such as Chrome. Press it, speak, and press it again to stop:
the words are added to the end of the text and nothing is sent. Typing while it
listens ends it. The language is the browser's. See the configuration reference ("Ask") for the
details.

To continue a chat, or a task's Agent tab, in another tool, look at the small
grey line where the conversation starts (`Model … · effort … · mode … ·
session <id>`). Select the ID after `session` and copy it, then run
`claude --resume <id>` in the repository (for a Codex agent it is the thread
ID). The line stays after the session finishes. It has no ID until the agent
has started.

## Agents on another machine

When a project lists runners in its Settings, Refine, Ask and Start agent are
used as before. These things differ:

- **Runner field.** Start agent, also for several tasks at once, has a "Runner"
  field when the project lists more than one. It shows the first online machine.
  Choose another one to keep the session there. If that one is offline, the
  dialog says that the start waits.
- **Limit of a machine.** A machine can have a limit on the agents working at
  once ([Runners](#runners)). At the limit Start agent shows a warning, and
  Start asks before it adds one more. Auto start waits for a free slot on that
  machine and does not go to the next one in the list. A session that stopped on
  the usage limit waits too, and its Agent tab says "Waiting for a free slot on
  studio (2 of 2 working)."
- **Waiting.** While no machine can take the work, the task says so in place:
  "Waiting for a runner. studio is offline since 14:02." It goes on by itself.
  "Cancel" takes it back, and a canceled start leaves no session.
- **Refine backends.** The Refine button and its menu offer what the machines in
  the project's list have, even while they are offline. When none has `claude` or
  `codex`, the button is disabled and its tooltip gives the reason.
- **Refine models.** The refine model fields in Preferences are checked on the
  default runners (`milepost runner default`). A field is disabled, with the
  reason below it, while none of them with that CLI is online.
- **Name.** The Agent tab shows the machine above the message box, left of the
  usage. A session on this server shows no name. The Preview link opens the
  `https` address of that machine.
- **Usage.** Each machine has its own plan usage, see [Usage](#usage). The
  warning in Start agent is about the machine selected there.
- **Runner offline.** The conversation stays readable and the agent there may
  still work. You can go on writing. An agent that still reaches the server
  takes your messages at once. Otherwise (the machine sleeps, say) they wait
  above the message box in the order they are delivered, and "Withdraw" removes
  one that was not delivered. A listed message leaves the message box. If its
  delivery fails, it comes back there with the reason. Restart and Rewind need the machine.
- **Finish while it is offline** works. The dialog warns that commits that were
  not pushed stay on that machine. Its worktree is removed when it is back. A
  merge waits for a runner.
- **Branches and Merged** read the repository on the runner. While it is away
  they give the reason in place of the state.

## Terminal

A shell in the browser, for looking at a file, a log or the state of a worktree
without changing to a terminal app. It needs a server token
([Access token](#preferences) in Preferences). Without one on the server the
buttons are not there.

Open it from one of these places:

- **A task**: press the terminal icon in the toolbar of the Agent tab. The shell
  starts in the worktree of the session, on the machine the session is on. The
  agent does not have to be running.
- **A project**: press the terminal icon next to the project's name in the Rail,
  or choose "Terminal" in the project menu on a phone. The shell starts in the
  repository of the project, on the first connected machine of its runner list,
  or on the server.
- **The palette**: "Open terminal" is the one of the current project.

The panel lies at the bottom of the window, and covers the screen on a phone. It
stays while you go to other pages. Its header has a tab for each open terminal,
the machine and directory, and three buttons:

- **New** starts one more shell in the same place.
- **End** stops the shell and what runs in it, as `exit` does.
- **Hide** puts the panel away. The shell goes on, also when you close the
  browser. The same button as before shows it again with its last output.

On a phone, the row of keys at the bottom has Esc, Tab, Ctrl, the arrows and
Ctrl-C. Ctrl applies to the next key. Move a finger over the output to scroll.

Use `!` in the message box of the Agent tab when the agent should see the result.
Use the terminal when it should not (the output has a secret, say), when a
program asks something or fills the screen, or when it runs longer than 2
minutes. milepost does not store what you type or what is printed, and the agent
is not told. Both work in the same files.

A terminal also ends when the worktree is removed, when its machine restarts and
after 24 hours in which no browser had it open. At most 10 are open at a time.
When a machine is offline or its milepost is too old, the panel gives the reason
with "Try again".

The shell reads your startup files. If they always start tmux, the panel shows
that tmux session and not the directory it was opened for. Leave it out when
`TERM_PROGRAM` is `milepost`, for example in `~/.zshrc`:

```sh
if [[ -z "$TMUX" && "$TERM_PROGRAM" != "milepost" ]]; then
  exec tmux new-session -A -s main
fi
```

## Usage

How much of the Claude Code and Codex plans is used. Look at it before you start
work. The Rail shows the 5-hour window of both with its reset time. The icon rail
and the phone show one number on the gauge icon, for the backend that the next
auto start would use. A dash means there is no value yet or the window has reset.

Press "Usage" for the 5-hour and weekly windows, when they reset and how old the
value is. "Refresh" asks the CLIs for the current usage, which spends a little
Claude usage. If a CLI gives no answer, the reason shows under it and the last
value stays.

When other machines are registered as runners, the popover has one part per
machine. "Refresh" asks all that are online. One that is offline says since when
and keeps its last value. The Rail and the badge show one machine, the first one
online in "Default runners" ([Preferences](#runners)), or this server when that
list is empty. Hover the numbers to see its name. If they stay a dash although
your agents run on another machine, add that machine to "Default runners".

## Questions in a task

Two boxes above the description list what is still undecided in it:

- "Open questions" holds the `**[TBD: ...]**` blanks. Answer them before the
  work starts. "Mark reviewed" stays disabled while one is left.
- "Ask during work" holds the `**[Ask during work: ...]**` markers
  (`**[実行中に確認: ...]**` in Japanese), for choices you make after seeing
  something, such as screenshots. Nothing has to be done there: press "Mark
  reviewed" and start the agent (an automatic start takes such a task too). The
  agent prepares the material, asks you in the Agent tab and writes your answer
  into the description. You can also answer early in the box, and the agent
  then does not ask.

A merged task is not closed automatically while either box has a row.

## Refine

The Refine screen is not where task proposals are reviewed (those cards appear
in the task detail, see the configuration reference "Refine"). It analyses the blanks
(`**[TBD: ...]**`) that refine left in past tasks and proposes short
instructions for the project's refine prompt, so the same question stops
coming back. Set "Period (days)" and "Max runs" and press "Run". The results
are listed as suggestions. "Approve" adds one to the refine prompt of the
project, "Reject" drops it (a reason is optional), and "Revoke" removes an
approved one from the "In effect" list. Nothing reaches the prompt without
approval. A weekly run happens on its own unless it is turned off for the
project. The Rail shows a badge with the number of pending suggestions.

The "AI searches" section at the bottom sums up the recorded runs of the Tasks
view AI search in the project, without calling the AI. It shows the totals
(succeeded and failed, "Filter" against "AI picked" with their share, saved
searches, backends and the time a search took), each condition with how often
it ran and the filters it became, each "AI picked" search with what the filter
could not say and the tasks the AI picked with their reasons ("Picked tasks"),
and the errors of failed searches. "Search period (days)" (empty for all) and
"Max searches" narrow what is counted. Use it to spot conditions worth a filter
key or a prompt change, then create a task for that. The records hold the newest
1000 searches of all projects together.

## Settings

Per-project settings: the project's name, repository path and language, and the
lists of statuses and task types (rename, reorder, add, remove, and choose which
status is the default). A status always belongs to one fixed category (backlog,
todo, in progress, waiting, done, canceled), and what a status means comes from
its category, not its name.

A new project has no repository. While it has none, on this server or on a
runner, "Create repository" appears under "Local repository path". Leave "Remote URL to clone" empty and milepost runs `git
init` with a README commit in its repos directory (`<repos dir>/<lowercase
prefix>`) and switches the project to local merge. Enter an https://, ssh:// or
user@host:path URL and it clones that repository instead. Either way the path
fills in on success. A failure shows git's message under the button and leaves
nothing behind, and a directory that already exists at that path is never
adopted: move or delete it first. The commit uses your git identity and signing
settings, and git runs with the environment of your login shell, so a `gpg` that
your shell finds also signs it under launchd. Set the path by
hand instead to use a repository you already have.

When "Default runners" in Preferences names other machines, the first one online
makes the repository, in its own repos directory. It then appears under "Runners"
with its path, and "Local repository path" stays empty. While none of them is
online, "Waiting for a runner" with the reason takes the place of the button, and
the repository is made when a machine is back. You can leave the page. "Cancel"
drops the request. If the machine could not make it, the reason stays under the
button and the project's settings are unchanged.

"Start agents on Todo tasks automatically" lets auto start take this project's
Todo tasks during the hours set in Preferences (Agent auto start). Under it,
"Also start a task outside the auto start hours when its prerequisite is
finished" (off by default) keeps a chain of `blocks` links going during the day:
when you close or merge a prerequisite, the Todo task that waited only for it
starts within about a minute, or once an agent slot is free. The start comment
names the prerequisite. Todo tasks that waited for nothing still wait for the
hours, a manual "off" of auto start still stops everything, and a start that
failed is tried again only in the next hours. The box can be ticked only while
the one above it is on. Untick it to go back to the hours only.

"Close finished tasks automatically" (off by default) moves a task to Done when
its work is finished and nothing is left for you. Turn it on once per project. It does not
depend on "Automatic merge" and changes nothing for tasks that wait for you.

1. An agent works as usual, merges its own work (or makes no branch at all) and
   leaves a completion record, a comment that begins with `Completion: done`.
2. When the agent is idle, milepost checks the task. If every condition holds,
   it ends the sessions, removes the worktrees and moves the task to Done, like
   "Finish without merging". A comment by `milepost-auto-close` lists what the
   decision rests on.
3. When something is missing, the task stays open and its Agent tab shows "Not
   closed automatically:" with every reason, for example a verification that was
   skipped, uncommitted changes or a pull request you merged yourself. Do what
   it names, or finish the task by hand as before. The line raises no badge and
   sends no notification.
4. To get a closed task back, move it to In Progress and start or resume a
   session.

A task is also kept when milepost cannot read something it needs. Deploying to
production is not a condition, so a closed task may not be deployed yet.

"Review merges in the Merged view" (on by default) shows or hides the Merged
view and its Unreviewed merges badge for the project.

"Runners" is the ordered list of machines that work on this project. Leave it
empty when everything runs on the server's own machine. To let another machine
work on it:

1. Register the machine once in Preferences ("Runners", below) and clone the
   repository there yourself. For a project with no repository yet, "Create
   repository" above does this and the next step for you.
2. Choose the machine under "Add a runner...", enter the path of the clone on
   that machine and press "Add". It may be offline. "This server" needs no path
   here, it uses "Local repository path".
3. Wait for "Repository found" next to the path. Until the machine has looked
   it says "Not checked yet", and otherwise the reason the path cannot be used.
4. With several machines, drag them into order or use the arrows. New work goes
   to the first one that is online.

The change is saved at once. Sessions that already exist stay where they are. A
project that merges locally takes only one runner, and the last path cannot be
removed while Refine runs automatically: the section shows the reason and keeps
the earlier list.

## Preferences

Settings of this browser and of the server, opened from the Rail or the palette
("Preferences"). It holds your actor name, theme, palette, fonts and font size,
the phone bar position, notification quiet hours, the auto start window and the
server, runners, updater and work kinds sections. Its Help section has the "Ask about
milepost" button.

"Export and import" at the top of This browser keeps the settings of this
browser when you reinstall the app or move to another browser:

1. Before you remove the app, press **Export settings**. The browser saves
   `milepost-preferences-<date>.json`.
2. After you added the app again, press **Import settings** and pick that file.
   Its settings replace the current ones at once, without a confirmation, so
   export first if you want to keep those.
3. Turn notifications on again if you want them. The file has the quiet hours,
   but the browser has to ask you for the permission.

The file has every setting of This browser, and also the collapsed Rail, the
full screen detail, the auto start hours and the last choices of the Start
agent dialog. It does not have the access token (the one stored in this
browser stays), server settings, drafts or recent tasks. A setting that is
missing or invalid in the file goes back to its default. A file that is not a
milepost settings file shows an error and changes nothing.

"Agent output retention" (Server section, Agent history) is the number of days
after an agent session ended (stopped, failed or finished) before its long
agent messages, tool results and tool inputs are replaced with a short note.
It is 90 by default and 0 keeps everything. The conversation, the tool names
and whether each call succeeded stay, and the Agent tab shows "Omitted after
the retention period" where text was dropped. The text cannot be brought back
except from a backup. Running, waiting and recently ended sessions are not
touched. milepost checks when the server starts and every hour.

### Runners

The machines that run Refine, Ask and agents for this server. "This server"
comes first and cannot be removed. Open the section once per machine to register
it, and later to see why something waits or how busy a machine is. With one
machine the only thing to set here is its limit, when it gets slow with many
agents.

**Register a machine.**

1. The server needs an access token first
   ([configuration](configuration.md#runners-on-other-machines)). On the other
   machine, install milepost, `git`, `gh` and `claude` or `codex`, and sign in to
   them.
2. Press "Add runner", enter a name such as `studio` and press "Create".
3. Run the two commands of the dialog on that machine. Each has a copy button.
   The first one asks for the code in the dialog, which works once and for 10
   minutes. Closed the dialog too early, or the code expired? "New code" in the
   row makes another one. To keep the runner going after a restart of the
   machine, load its launchd agent
   ([deploy guide](../deploy/README.md#runner-on-another-machine)).
4. The dialog and the row change from "Not connected yet" to "Online". Then
   choose the machine in the Settings of a project ("Runners").

**Read a row.** It shows whether the machine is online or since when it is
offline, and the version of `claude`, `codex`, `git` and `gh` it found. A tool
that is missing or not signed in is highlighted. Fix it on that machine. Two
bars show the CPU and memory in use, also for "This server". They are for you to
judge by: a high value stops nothing. They are missing while a machine is
offline, and when it runs an older milepost or neither macOS nor Linux. The next
line has the number of agents working and the limit. Below
is what runs there: a session links to its Agent tab, where Finish is, and other
work has "Cancel" unless it already changes something.

**Follow an update.** Other machines move to the version of the server by
themselves, also to an older one. You only look here when you want to know how far
they are or why one stayed behind. The line under the name has the commit the
machine runs and one of these:

| Text | Meaning |
| --- | --- |
| Same as the server | Nothing to do. |
| Updating: downloading | It gets and checks the new version, and still takes work. |
| Waiting for the build | The version of the server is not published yet. It looks again every 5 minutes. |
| Updating: waiting for 2 jobs | It takes no new jobs and lets these end, without a time limit. They are listed in the row. "Cancel" on one ends the wait for it. |
| Updating: restarting | It starts the new version. |
| Update failed: did not start. Still on the old version | It went back to the old version and works as before. "Retry" tries once more. Without it, the next version of the server is tried. |
| Not updating: local build | It stays on its version. The text names the reason, such as `auto_update` being off or a folder it cannot write to. |

Agents that work on the machine go on during all of this. New jobs go to the next
machine of the project, or wait with "Runner studio is updating". A machine without
this line has a version that cannot update itself yet: update it by hand once
([deploy guide](../deploy/README.md#update-a-runner)). "This server" has no line
either, since it is updated with the server.

**Limit the agents of a machine.** Enter a number in "At most ... at once" and
press Enter or leave the field. It is saved at once. Empty the field for no
limit, which is how every machine begins. Agents that wait for you and Ask chats
do not count. At the limit automatic starts wait, you can still start one after
a confirmation, and agents that work already go on. "At most N agents working at
once" under Agent auto start applies as well, to all machines together.

**What waits.** "Waiting for a runner" lists the work no machine has taken, with
the reason, such as "studio is offline since 14:02". Nothing has to be pressed
when the machine comes back. "Cancel" takes the work back: the task stays as it
was before a Refine, and a waiting start is removed.

**Default runners** is the list for work that belongs to no repository, such as
AI search and the Ask chats of a project with neither a repository nor runners,
such as the Inbox. New repositories ("Create repository" in a project's settings)
are made there too. It shows once another machine is registered. The first one online is
used, and with an empty list this server does the work.

**Stop using a machine.** "Disable" gives it no new work and keeps the
registration ("Enable" undoes it). "Revoke" names the sessions that end, asks
once and then ends the machine's access. It cannot be undone, but the machine can
be added again as a new runner. Files there are not deleted, so commits that were
not pushed stay on it.

### Server update

Installs a newer milepost on the server, without a Mac and without a terminal. Use it
in the morning or after a merge you want to use. It works from a phone. Open
Preferences, "Server update", or "Preferences: Server update" in the palette. The
section is there only when the server has `enabled = true` under `[updater]`, see
[Remote update](../deploy/README.md#remote-update).

1. Compare "Running" with "Latest build". The latest build is the newest commit of
   `main` that passed CI, so it can appear about 10 minutes after a merge. A change of
   documentation only gets no build. "See changes" opens the comparison on GitHub.
   "Check for updates" looks again now and changes nothing.
2. Press "Update". The dialog names the commit and the work on the server that the
   restart interrupts. When runners have to be updated before they get jobs again, or
   sessions have to be restarted later, it lists them. Agent sessions and jobs on
   runners go on.
3. Press "Update" in the dialog ("Update anyway" when work is interrupted). The
   steps are Downloading, Checking, Backing up the database, Replacing the binary and
   Waiting for the new server. "Reconnecting" in between is the restart. You can close
   the page, the update goes on.
4. It ends with "Updated to ...", and the page offers a reload. Press it to get the
   new screens.

**When it fails.** "Failed: ..." says why, and the log is below it. Before "Replacing
the binary" nothing was changed. "Rolled back: ..." means that the new server did not
start. The old version runs again with the database from before, and there is nothing
to repair before the next try. If the machine restarted during the update, the message says that it was
interrupted. Look at "Running" before you try again.

**What happens to runners.** They follow the new version by themselves after the server
restarted, see [Update a runner](../deploy/README.md#update-a-runner). Preferences,
Runners shows their progress and any that do not.

**What it does not do.** It does not replace the service files. When "The service files changed" is shown, run the
command it names on a Mac. It does not go back to an older version.

**When the web UI does not open**, use `make rollback-vps` or `make deploy-vps` from a
Mac.

### Sections

A row of links under the title lists the sections (Help, This browser, Server,
Work kinds, Runners, Claude Code and Codex, Server update). Pressing one scrolls to that
section and puts its name in the URL (`/preferences#server`), so a link to a
section can be bookmarked. Opened that way, the section stays at the top while the
settings above it load, until you scroll, tap or press a key. Moving between sections does not trigger the
unsaved-changes warning. The palette has a "Preferences: <section>" entry for
each one, which opens Preferences at that section.

## Disk

The worktrees of every project, largest first, with the free space of the
disk. Open it from the Rail (Disk, above Preferences) or the palette ("Disk"),
when the disk is low. On a phone it is in the project menu, above Preferences,
and in the same palette. It belongs to no project, like Preferences.

Each row shows the path, the size, how much of it is ignored files (caches and
build output), the project and branch, and "Uncommitted changes" when there are
any. When an agent session used the worktree, the row also shows its task: the ID
and title (press them to open the task), the task status and the session state.
A row without one says "No task". Next to the branch the row says whether its
work is merged:

- **Merged**: a merge commit in main (yours or `origin/main`) holds it.
- **Pull request merged**: its last commit is the head of a merged pull request,
  as after a squash merge.
- **All commits in main**: it has no commits outside main. This is a branch
  without work of its own, or one that was fast-forwarded.
- **Not merged**: it has commits that are not in main.
- **Merge state unknown**: git could not tell. Check before you remove it.

git judges this from what was last fetched, and milepost from the last check of the
pull request, so a merge made a moment ago can still show as not merged.

The list has the worktrees git knows for each project's repository (also the
ones made by hand), not the main checkout. A directory under the worktree root
that git does not list shows as "Not registered with git". The list reads the disk and can take a few seconds.

When a project uses runners on other machines
([configuration](configuration.md#runners-on-other-machines)), the page has one
group per machine, first "This server", each with its free space.
A group that says "Not shown" gives the reason, such as a runner that is
offline. Open the page again when it is back. The buttons work on the machine of the row.

- **Clean cache** deletes only the files git ignores. The branch, commits,
  tracked files and uncommitted changes stay, and local files are copied in
  again. On an idle session it first ends the agent's host: the session shows
  stopped until you send a message (Continue), and the next build starts cold.
  A toast tells how much was freed.
- **Remove worktree** first says what it will do: what is deleted, what happens
  to the branch, and which sessions end. Confirm remove does it, Cancel does
  nothing. For a task's worktree it finishes all unfinished agent sessions of the
  task without merging (like Finish in the Agent tab, but the task keeps its
  status), which removes their worktrees too. The branch stays, except that
  finishing deletes a branch it finds merged. A worktree with uncommitted changes
  is not removed: commit or discard them in the worktree first. An empty
  directory that git does not list is removed without asking. While the session
  that used it is not finished, finish that on the task first.

Both buttons are disabled with the reason while the agent works (running,
waiting for you, or starting). The screen never changes a running agent's files.

## Page layout

A screen with one column is centered at one of two widths. Settings and
Preferences are forms and use the narrower one (640px). Milestones, Labels,
Schedules, Branches, Refine and Disk are lists and use the wider one (880px). Ask and
the task list have two panes and fill the available width. On a phone every
screen uses the full width. Buttons and inputs in one row have the same height,
and a phone has one touch size (44px).

## Help (Ask about milepost)

"Ask about milepost" (Help section of Preferences, or the palette) opens a chat
about using milepost itself. It belongs to no project. It can read only the
documents embedded in the running binary, so its answers match the version you
run, and it cannot read your repositories or tasks. If the documents do not
cover a question it says so. The same documents print with `milepost docs`.

## Reviewing a task's changes

### Read the changes yourself

When an agent is done, or part way, read what it changed on the "Files changed"
screen. It works like the tab of that name on a GitHub pull request, and it also
shows what is not committed yet.

1. In the task's Agent tab, press the changes button in the toolbar. "View all
   changes" opens the screen at the top, and a file name opens it at that file.
2. Scroll to read every file in order, or pick one in the tree on the left. On a
   phone, "Files" opens the tree. "Filter files" narrows it. Picking a file
   scrolls to it and hides nothing.
3. Each file shows its changes with three lines around them. "Show N unchanged
   lines" opens what was left out. "Split" puts the old and the new side next
   to each other, and "Unified" goes back. The browser remembers the choice. On
   a phone, swipe a file sideways to see the new side in Split.
4. A Markdown file has "Rendered" to read the document as it is now, and "Diff"
   to go back.
5. Tick "Viewed" when you are done with a file. It collapses and the counter at
   the top moves. The tick goes away when the agent changes the file again.
   Ticks are kept in this browser only.
6. "Refresh" reads the changes again. "Back to Agent" returns to the session, to
   answer or to merge.

To read a file the agent did not change, for example the code around a change,
press "All files" at the top, or "Browse all files" under the changes button in the
Agent tab. The tree then has every file of the worktree, with a mark on the ones
that changed. Folders start closed, and "Filter files" finds a file by any part
of its path. Pick one to read it: an unchanged file is shown whole, a changed one
as its changes. Only the picked file is on the screen. "Changes" goes back to
reading the changes one after the other. Ignored files (by `.gitignore`) are not
listed, and a file over 512 KiB is not shown. A session on a runner that runs an
older milepost cannot list its files. The screen says so, and "Changes" still
works. Update the runner to use it.

Lock files, deleted files and files with more than 500 changed lines start
collapsed. Press the arrow next to the path to open one. The screen never
changes the worktree. Once a session is finished its worktree is gone and there
is nothing to show, so look at the pull request instead.

A path in the conversation still opens that one file in the File tab.

### Ask for an independent review

In a task's Agent tab and in the palette ("Review this task's changes") you
can start an independent review: a separate chat in the task's Ask tab that
challenges the implementation. It is started only on request and does not
affect merging or the task status.

## Design tokens

For contributors. The CSS Modules in `web/src` do not write radius, spacing,
text size, control height, shadow, z-index or page width as literals. Pick a
step from `web/src/styles/tokens.css` (`--space-4`, `--text-md`,
`--radius-md`, `--control-md`, `--shadow-popover`, `--z-popover`,
`--page-form`) and do not invent a value. If no step fits, update the scale in
the spec and `tokens.css`, not just one component. Breakpoints are `(max-width: 767px)` for a phone
and `(min-width: 1024px)` for wide screens. `web/src/styles/tokens.test.ts`
counts the literals and fails when one is added, and it lists the few that stay
by design. The scales and the reasons are in
`docs/superpowers/specs/2026-12-01-fuda-design-tokens-design.md`.

### Approve a remote MCP client

On a server with scoped OAuth enabled, start the login from your local MCP
client. The browser opens a separate Milepost consent page. Confirm the
client and loopback callback, enter the owner token on that page, and
enter the project prefixes to grant. Select the write option only if the
client needs to manage tasks and comments or record related work such as a pull request. The client also
sees the GitHub repository URL of each granted project. After Authorize, the
browser returns to the client. This is separate from Web UI authentication;
it does not give the client the owner's credential.

In the Agent tab, the session toolbar shows every pull request linked to the
task, including references and merged or closed pull requests. Press a status
icon and PR number to open GitHub in a new tab before merging. Links wrap on
narrow screens and stay above the scrolling conversation. Newly linked pull
requests appear automatically, including while the agent is working. Opening
the tab refreshes their GitHub status. No links appear when none are recorded.
