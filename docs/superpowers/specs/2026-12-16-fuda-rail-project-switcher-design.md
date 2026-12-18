# Rail project switcher

The Rail listed every project as one row each, above the current project's
sections (Tasks to Settings) and the footer (indicators, Usage, Search,
Preferences). The whole Rail was one scroll area, so with a dozen projects and
a short window the sections and the footer were pushed below the fold.

The project list becomes a menu. The Rail keeps one button for the current
project at the place of the list, and the button opens a dropdown with every
project. The Rail's height no longer depends on the number of projects, so the
sections and the footer stay visible. The order of the Rail (projects, then
sections, then search) stays as section 4.1 of the web UI design describes it.

The phone has its own project menu in the top bar and does not change.

## Decisions

- The button shows the current project's chip and name, the number of sessions
  that need you in the other projects, and a chevron. The current project's own
  sessions already show on Tasks and Ask, so they are not counted again.
- Preferences is not inside a project, so its URL names none. There the
  Rail and the phone menu keep the project opened last (the one the root
  page redirects to): the button names it and its sections stay, with none
  of them marked as the current page. Only when no project was opened yet,
  or that project is archived or deleted, the button reads "Projects", the
  badge counts every project and the sections are hidden.
- The dropdown lists the projects in the order of the old list (inbox first).
  Each row has the chip, the name, the Needs you badge and the open count, as
  the old rows did. The current project is marked. A row whose project has
  unreviewed merges or pending Refine suggestions keeps the tooltip with those
  counts.
- The dropdown is as tall as the window allows and scrolls inside when the
  projects do not fit. On open it scrolls the current project into view.
- On the icon rail (a collapsed rail, or 768px to 1023px) the button shows only
  the chip and the badge. Its tooltip gives the project name and the count.
- Rejected: a separate scroll area for the list inside the Rail (looked cramped
  with the fade at its edge), folding the list behind "Show more" (projects off
  the short list are hard to pick), and moving the sections above the list
  (changes the order and the flow of picking a project first).

## How the owner uses it

When: to switch to another project, or to see which project has sessions
waiting for you.

1. Look at the button at the top of the Rail, under the milepost name. It names
   the project you are in. A number on it means sessions in other projects need
   you.
2. Click it (or focus it and press Enter or Space). A menu opens with every
   project, the inbox first. Each row shows the number of sessions that need
   you and the number of open tasks. Hover a row to see its unreviewed merges
   and pending Refine suggestions.
3. Click a project, or move with the arrow keys and press Enter. The menu
   closes and the project's task list opens. Typing the first letters of a
   name moves to it.
4. Press Escape or click outside to close the menu without switching.

The menu only switches projects. It does not create, archive or reorder
projects: those stay in the palette and in the project settings. The palette's
"Switch to project" entries still work as before.
