# App icon and task ID look after the rename

The project was renamed from fuda to milepost. Two visuals still carried the
old name's motif, a tag (札): the PWA app icon and the drawing of the task ID.
This note replaces the decision "the ID is drawn as a tag" in
`2026-12-01-fuda-visual-direction-design.md`. That document stays as history.

## Decisions

### App icon: a milepost stone

A white stone with a round top and two bands cut across it, on the existing
`#2f6fed` background. The monogram "m" was rejected: drawn with arithmetic it
is rough and loses its shape at 32px. The stone is still readable at that size.

`web/scripts/make-icons.mjs` draws it, and the three PNGs in
`web/public/icons/` are its committed output. The glyph stays inside the safe
zone (60% for the maskable icon), so a circular crop keeps it whole.

An installed PWA keeps its old icon until it is removed and added again.

### Task ID: a quiet rounded box

The punch hole and the extra left padding are gone. What stays: the box with a
`--tag-bg` fill and a `--tag-edge` border at 40% mix, the muted prefix and
full-color number, the fixed minimum width of 10ch, and the 1.25 times size in
the detail header. A short vertical line at the left edge (a stone mark) was
rejected because it reads as a second priority stripe next to the 3px one.

The copyable text is still the plain ID. The `--tag-*` tokens and the `.tag`
class keep their names: renaming them touches the token ratchet test for no
change in behavior.
