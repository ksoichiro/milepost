// The list focuses a detail field by its data-shortcut name. A textarea gets
// setSelectionRange; the Markdown editor listens for this event instead. Kept
// apart from the editor so the list does not load CodeMirror.
export const focusEndEvent = "milepost:focus-end";
