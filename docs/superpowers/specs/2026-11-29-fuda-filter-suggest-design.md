# Filter suggestions design

The Tasks view filter box accepts 12 keys, but nothing on screen lists them,
and the names of the project's labels, statuses, types and milestones have to
be remembered. This design adds a candidate list under the box. It only
helps to type the filter text. The filter language
(`internal/query/query.go`) and the API do not change.

## How the owner uses it

When: the owner builds a filter in the Tasks view, before applying it or
before saving it as a shortcut chip, and does not remember a key or the exact
name of a label, status, type or milestone.

Where: the filter box at the top of the Tasks list (`/` focuses it). There is
no new button or setting.

Steps:

1. Type the start of a key, for example `la`. A list shows the keys that start
   with it (`label:`). Nothing shows while the box is empty or the typed word
   matches no key.
2. Pick a key: click or tap it, or press ↑ or ↓ then Enter. (Tab does not pick
   a key unless one is highlighted, so it still moves focus while a plain
   word is typed.) The key is written into the box with its colon, and the list
   of values follows at once.
3. After `label:`, `status:`, `type:` or `milestone:` the list shows the names
   of this project. After `priority:`, `category:`, `open:` or `blocked:` it
   shows the fixed values. Typing narrows the list (any part of the name
   matches, case does not matter). A `-` before the key (a negated term) works
   the same way.
4. Pick a value the same way. Tab takes the first value, or the highlighted one. A name with a space is written in quotes
   (`label:"needs review"`), and a space is added after it so the next term
   can be typed.
5. The filter is applied as before: after a short pause, or with Enter when
   no candidate is chosen. Picking a candidate does not apply it by itself
   beyond that normal pause.

What it does not do: it does not check that the filter is valid, it does not
list `project:`, `parent:`, `pr:` or `branch:` values, and it does not offer
names that contain a double quote (the filter language cannot write them).

Closing: `Esc` closes the list and leaves the text as it is. Typing again
opens it. A second `Esc` behaves as it did before. Moving focus away also
closes it.

When done: the owner presses Enter or waits, then optionally saves the
filter as a chip.

## Behavior

- The token under the caret is the one completed. Other terms in the box are
  left alone, and the caret moves to just after the inserted text.
- Keys offered: the 12 keys of the filter language. Fixed values: priority
  `P0` to `P3`, category `backlog`, `todo`, `in_progress`, `waiting`, `done`,
  `canceled`, `open` `true`, `false`, `all`, `blocked` `true`, `false`.
- When the typed token is already the only candidate, no list is shown.
- The list is a listbox below the box. The box keeps focus, and the active
  option is exposed with `aria-activedescendant`. Rows are at least 32px
  high, so they can be tapped.
- Keys during an IME composition go to the composition, not the list.

## Tests

- `filterSuggest.test.ts`: key and value candidates, quoting, negation, only
  the token under the caret is replaced.
- `TaskListToolbar.test.tsx`: the list opens and a pick fills the box (mouse),
  ↑↓ Enter, Tab, `Esc` closes first and is not passed on, and Enter without a
  chosen candidate still applies the filter.
