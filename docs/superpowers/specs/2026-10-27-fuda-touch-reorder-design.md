# fuda touch reorder: drag and drop on phones and tablets

Date: 2026-10-27. Status: approved, not implemented.

Extends [the polish design](2026-10-25-fuda-polish-design.md), whose
section 2 listed drag and drop on touch devices as a non-goal and whose
section 4.1 limited dragging to a fine pointer. Everything else in that
document still applies: drop targets, the one-request-per-drop rule,
optimistic updates, the insertion line, the dimmed source row, the
Escape and key guard behavior.

## 1. Intent

The owner does the morning triage on an Android phone (Chrome) as well
as on the MacBook. The part of the triage that does not work on the phone today is
ordering tasks inside a priority group: deciding which P1 comes first.
On a touch screen the task list has no way to reorder at all. Drag and
drop is mouse-only, and the keyboard moves (`Alt+↑/↓`,
`Alt+Shift+↑/↓`) need a keyboard. Changing the priority label itself
already works by tapping the chip; that is not the gap.

The owner compared a drag handle, a move menu (up, down, top, bottom),
and both, on a phone mockup, and chose the drag handle. A move can go
past the visible part of the list.

## 2. Goals, non-goals, anti-goals

### Goals

- On a touch device (coarse primary pointer), every list that can be
  dragged with a mouse can also be dragged by touch: the task list,
  milestones, and the statuses and task types in project settings.
- Dragging starts from a visible grip, so scrolling the list and tapping
  a row work exactly as before.
- A drag can move a row beyond the visible part of the list: the list
  scrolls while the finger is held near the top or bottom edge.
- A drop does what the same drop does with a mouse, including a drop
  in another group of the task list (which changes priority, status or
  whatever the list is grouped by, as on the desktop).

### Non-goals

- A move menu ("move to top", "move up", ...) on the task row or in the
  task detail. The keyboard moves stay as they are.
- Long-press to drag a whole task row. It is hard to discover and
  competes with the browser's own long-press.
- Changing the mouse behavior. With a fine pointer the whole task row
  stays the drag source and no grip is shown on task rows.
- Dragging on a device whose pointer kind changes mid-session (polish
  design 4.1 still holds: evaluated once per session).

### Anti-goals

- A scroll gesture on a task row starting a drag, or a tap on a row
  doing anything other than what it does today (open the detail on a
  phone, select on a tablet).
- A tap or drag on the grip also counting as a tap on the row (on a
  phone that would navigate to the detail page).
- The browser's long-press callout, text selection or page bounce
  firing while the grip is held.

## 3. Constraints

- The device that must work is the owner's Android phone in Chrome.
  iOS Safari and tablets should work by the same mechanism but are not
  checked on hardware.
- Same stack and pins as the slice 2 and 3 plans. No new dependency is
  expected: `@dnd-kit/core` already handles touch through pointer
  events once the handle has `touch-action: none`.
- The gzipped entry bundle budget (`make web-size`, 256000 bytes) still
  applies.
- Comments and identifiers in English, conventional commits, files end
  with a newline.

## 4. Decisions

### 4.1 Where dragging is available

Replaces polish design 4.1. Dragging is available with any primary
pointer. What changes with the pointer kind is the drag source on task
rows:

| Pointer | Task list | Milestones, statuses, task types |
|---|---|---|
| fine (mouse, pen) | whole row, no grip (unchanged) | existing grip (unchanged) |
| coarse (touch) | grip on each row | existing grip, now active |

The pointer kind is read once per render through `finePointer()` as
today. Viewport width does not decide anything: a tablet in the
two-pane layout gets the grip because its pointer is coarse.

The Move up and Move down buttons in milestones and project settings
stay on every device.

### 4.2 The task row grip

- A grip (the same `GripVertical` icon the other lists use) at the left
  edge of every task row, in both the single-line and the stacked
  layout, only when the pointer is coarse.
- The grip is the dnd-kit drag source; the row stays the drop target.
  The grip has `touch-action: none`; the row keeps the default so that
  vertical scrolling over the row still scrolls.
- The grip's touch target is at least 24 by 24 CSS px (WCAG 2.2, 2.5.8)
  so it is easy to hit without widening the row much. In the stacked
  phone layout it sits at the start of line one. The existing 16 px grips of the other lists get the same
  minimum target under `(pointer: coarse)` only, so the desktop look
  does not change (builder's call recorded by the designer).
- The grip is not focusable and is hidden from assistive tech, like the
  existing grips: it is a pointer affordance only.
- A click on the grip does not reach the row's click handler.
- While the title is being edited inline the grip keeps its place but
  has no listeners, as the row listeners are left off today, so the
  title does not shift.

### 4.3 Sensor

The existing pointer sensor with an activation distance (6 px today)
starts the drag from the grip. Because the grip has
`touch-action: none`, the browser does not claim the gesture for
scrolling. No delay and no `TouchSensor` are needed. The builder may
raise the distance for touch if 6 px proves too twitchy on the device,
and records the value and why in a comment.

### 4.4 Scrolling during a drag

dnd-kit's auto-scroll (on by default in `DndContext`) scrolls the
nearest scrollable ancestor when the pointer approaches its edge. The
builder confirms it scrolls the list on a phone and a tablet layout,
whichever element is the scroll container there, and adjusts
`autoScroll` options only if it does not. The drop target and side are
measured after scrolling, so the insertion line matches the drop as it
does on the desktop.

### 4.5 Browser gestures on the grip

On the grip, suppress what a held finger would otherwise trigger on
iOS Safari and Android Chrome: text selection (`user-select: none`), the
long-press callout (`-webkit-touch-callout: none`), and the context
menu. This applies to the existing grips as well.

### 4.6 Checking on the owner's phone

The plan ends with a checkpoint before merge: the builder runs
`make preview` and the owner tries every draggable list on the Android
phone, including a task drag past the visible edge. The activation
distance (4.3), auto-scroll (4.4) and gesture suppression (4.5) are
tuned from that feedback. The change is not merged until the owner says
it works.

### 4.7 Documentation

- Polish design: the touch non-goal in section 2 and section 4.1 point
  to this document.
- `AGENTS.md` status gets one line when this merges.

## 5. Left to the builder

- How `TaskRow` takes the grip: a separate handle ref and listeners
  next to today's whole-row `dragHandle`, or one prop that says which
  element gets the listeners. `DraggableTaskRow` exists only under a
  `DndContext`, so `TaskList` must now render the `DndContext` for both
  pointer kinds; `ReorderList` must stop returning bare children for a
  coarse pointer.
- Exact grip width and padding.
- Whether the activation distance for touch differs from the mouse one
  (4.3).
- Tests. Expected at least: component tests that a coarse pointer
  renders a grip on task rows and active handles on the ranked lists,
  that a fine pointer renders no task grip, and that a click on the grip
  does not select or open the row; a Playwright flow in the phone
  project that drags a task by its grip within a group and, separately,
  past the visible edge so the list scrolls. Playwright has no touch
  drag API and `page.mouse` sends mouse pointer events, which would not
  exercise `touch-action`, so the flow sends real touch input through a
  small CDP `Input.dispatchTouchEvent` helper (designer's call). An
  Android preset such as Pixel 7 fits the owner's device better than the
  iPhone 14 one. The builder confirms the emulation reports a coarse
  pointer before relying on it. The `mockViewport`
  stub ties coarse to widths below 768 px; a tablet case may need a
  separate pointer override.
