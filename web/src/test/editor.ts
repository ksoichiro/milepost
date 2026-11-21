import { EditorView } from "@codemirror/view";
import { act } from "@testing-library/react";

// jsdom cannot drive contenteditable input like a browser, so tests read and
// write the Markdown editor through its CodeMirror view.
export function editorView(element: HTMLElement): EditorView {
  const view = EditorView.findFromDOM(element);
  if (!view) throw new Error("not a Markdown editor");
  return view;
}

export function editorText(element: HTMLElement): string {
  return editorView(element).state.doc.toString();
}

// Types at the cursor, as keystrokes would. An editor without focus is
// focused first with the cursor at the end, as a click there would.
export function typeInEditor(element: HTMLElement, text: string) {
  const view = editorView(element);
  act(() => {
    if (!view.hasFocus) {
      view.focus();
      view.dispatch({ selection: { anchor: view.state.doc.length } });
    }
    const { from, to } = view.state.selection.main;
    view.dispatch({
      changes: { from, to, insert: text },
      selection: { anchor: from + text.length },
      userEvent: "input.type",
    });
  });
}

// Replaces the whole text, as select-all and typing would.
export function setEditorText(element: HTMLElement, text: string) {
  const view = editorView(element);
  act(() => {
    view.focus();
    view.dispatch({
      changes: { from: 0, to: view.state.doc.length, insert: text },
      selection: { anchor: text.length },
      userEvent: "input.type",
    });
  });
}

export function placeCursor(element: HTMLElement, pos: number) {
  const view = editorView(element);
  act(() => {
    view.focus();
    view.dispatch({ selection: { anchor: pos } });
  });
}
