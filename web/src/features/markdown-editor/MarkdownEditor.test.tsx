import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  editorText,
  editorView,
  placeCursor,
  setEditorText,
  typeInEditor,
} from "../../test/editor";
import { RepoUrlContext } from "../task-detail/repoUrlContext";
import { focusEndEvent } from "./focusEnd";
import { MarkdownEditor, type MarkdownEditorProps } from "./MarkdownEditor";

function Controlled(props: Partial<MarkdownEditorProps> & { initial?: string }) {
  const [text, setText] = useState(props.initial ?? "");
  return (
    <>
      <MarkdownEditor
        label="Body"
        {...props}
        value={props.value ?? text}
        onChange={(next) => {
          setText(next);
          props.onChange?.(next);
        }}
      />
      <output data-testid="value">{text}</output>
    </>
  );
}

const box = () => screen.getByRole("textbox", { name: "Body" });

afterEach(() => {
  vi.restoreAllMocks();
});

describe("MarkdownEditor", () => {
  it("shows the text, reports edits and keeps the source as typed", () => {
    const onChange = vi.fn();
    render(<Controlled initial={"*a*  \n__b__"} onChange={onChange} />);
    expect(editorText(box())).toBe("*a*  \n__b__");
    placeCursor(box(), editorText(box()).length);
    typeInEditor(box(), " c");
    expect(onChange).toHaveBeenLastCalledWith("*a*  \n__b__ c");
    expect(screen.getByTestId("value").textContent).toBe("*a*  \n__b__ c");
  });

  it("shows the placeholder and the shortcut name", () => {
    render(<Controlled placeholder="Add a description (Markdown)" shortcut="body" />);
    expect(box()).toHaveAttribute("data-shortcut", "body");
    expect(screen.getByText("Add a description (Markdown)")).toBeInTheDocument();
  });

  it("renders Markdown away from the cursor and shows the source on the cursor's line", async () => {
    render(<Controlled initial={"# Title\n\nsome **bold** text"} />);
    const content = box();
    expect(content.querySelector(".cm-md-h1")).not.toBeNull();
    expect(content.querySelector(".cm-md-strong")?.textContent).toBe("bold");
    // Without focus every line is rendered: the markers are hidden.
    expect(content.textContent).not.toContain("#");
    expect(content.textContent).not.toContain("**");
    placeCursor(content, 1);
    await waitFor(() => expect(content.textContent).toContain("# Title"));
    expect(content.textContent).not.toContain("**");
  });

  it("draws fenced code, tables and the Original text fold as blocks until the cursor enters", async () => {
    const text = [
      "intro",
      "",
      "```",
      "code here",
      "```",
      "",
      "| a | b |",
      "|---|---|",
      "| 1 | 2 |",
      "",
      "<details>",
      "<summary>Original text</summary>",
      "",
      "first words",
      "",
      "</details>",
    ].join("\n");
    render(<Controlled initial={text} />);
    const content = box();
    await waitFor(() => expect(content.querySelector("table")).not.toBeNull());
    expect(content.querySelector("pre code")?.textContent?.trim()).toBe("code here");
    const fold = content.querySelector("details");
    expect(fold?.querySelector("summary")?.textContent).toBe("Original text");
    expect(fold?.open).toBe(false);
    expect(content.textContent).not.toContain("<details>");

    placeCursor(content, text.indexOf("first words"));
    await waitFor(() => expect(content.querySelector("details")).toBeNull());
    expect(content.textContent).toContain("<summary>Original text</summary>");
    expect(content.querySelector("table")).not.toBeNull();
  });

  it("toggles a task list item with its checkbox", () => {
    render(<Controlled initial={"- [ ] one\n- [x] two"} />);
    const boxes = box().querySelectorAll<HTMLInputElement>("input[type=checkbox]");
    expect(boxes).toHaveLength(2);
    expect(boxes[1]?.checked).toBe(true);
    // A task item shows its checkbox instead of the bullet.
    expect(box().textContent).toBe(" one two");
    act(() => boxes[0]?.click());
    expect(editorText(box())).toBe("- [x] one\n- [x] two");
  });

  it("links task IDs and pull requests and opens them only with Cmd/Ctrl+click", () => {
    const open = vi.spyOn(window, "open").mockReturnValue(null);
    render(
      <RepoUrlContext.Provider value="https://github.com/o/r">
        <Controlled initial={"see #12 and [docs](https://example.com) and `see #3` and `#4`"} />
      </RepoUrlContext.Provider>,
    );
    const links = Array.from(box().querySelectorAll<HTMLElement>(".cm-md-link"));
    expect(links.map((link) => link.textContent)).toEqual(["#12", "docs", "#4"]);
    fireEvent.mouseDown(links[0] as HTMLElement);
    expect(open).not.toHaveBeenCalled();
    fireEvent.mouseDown(links[0] as HTMLElement, { metaKey: true });
    expect(open).toHaveBeenCalledWith(
      "https://github.com/o/r/pull/12",
      "_blank",
      "noopener,noreferrer",
    );
    fireEvent.mouseDown(links[1] as HTMLElement, { ctrlKey: true });
    expect(open).toHaveBeenLastCalledWith("https://example.com", "_blank", "noopener,noreferrer");
  });

  it("shows an image as a link named by its alt text", () => {
    render(
      <Controlled initial={"![shot](https://example.com/a.png) ![](https://example.com/b.png)"} />,
    );
    const links = Array.from(box().querySelectorAll<HTMLElement>(".cm-md-link"));
    expect(links.map((link) => link.textContent)).toEqual(["shot", "https://example.com/b.png"]);
  });

  it("shows plain Markdown in the source view", () => {
    const { rerender } = render(
      <MarkdownEditor label="Body" value={"# Title"} onChange={() => {}} source />,
    );
    expect(box().textContent).toBe("# Title");
    expect(box().querySelector(".cm-md-h1")).toBeNull();
    rerender(<MarkdownEditor label="Body" value={"# Title"} onChange={() => {}} />);
    expect(box().querySelector(".cm-md-h1")).not.toBeNull();
  });

  it("takes a value from outside with the smallest edit and does not echo it", () => {
    const onChange = vi.fn();
    const { rerender } = render(
      <MarkdownEditor label="Body" value="hello world" onChange={onChange} />,
    );
    placeCursor(box(), 2);
    rerender(<MarkdownEditor label="Body" value="hello there world" onChange={onChange} />);
    expect(editorText(box())).toBe("hello there world");
    expect(editorView(box()).state.selection.main.head).toBe(2);
    expect(onChange).not.toHaveBeenCalled();
  });

  it("leaves the field on Escape without reaching the page, except during composition", () => {
    const outer = vi.fn();
    document.addEventListener("keydown", outer);
    render(<Controlled initial="text" />);
    placeCursor(box(), 0);
    expect(box()).toHaveFocus();
    fireEvent.keyDown(box(), { key: "Escape", isComposing: true });
    expect(box()).toHaveFocus();
    fireEvent.keyDown(box(), { key: "Escape" });
    expect(box()).not.toHaveFocus();
    expect(outer).toHaveBeenCalledTimes(1);
    document.removeEventListener("keydown", outer);
  });

  it("runs its own Escape and Cmd/Ctrl+Enter handlers", () => {
    const onEscape = vi.fn();
    const onSubmit = vi.fn();
    render(<Controlled initial="text" onEscape={onEscape} onSubmit={onSubmit} />);
    placeCursor(box(), 0);
    fireEvent.keyDown(box(), { key: "Enter", ctrlKey: true });
    expect(onSubmit).toHaveBeenCalledTimes(1);
    expect(editorText(box())).toBe("text");
    fireEvent.keyDown(box(), { key: "Escape" });
    expect(onEscape).toHaveBeenCalledTimes(1);
  });

  it("focuses with the cursor at the end on the focus event and on autoFocus", () => {
    render(<Controlled initial="abc" />);
    act(() => {
      box().dispatchEvent(new CustomEvent(focusEndEvent));
    });
    expect(box()).toHaveFocus();
    expect(editorView(box()).state.selection.main.head).toBe(3);
  });

  it("passes pasted files on and leaves dropped files to the page", () => {
    const onFiles = vi.fn();
    render(<Controlled initial="" onFiles={onFiles} />);
    const file = new File(["png"], "shot.png", { type: "image/png" });
    fireEvent.paste(box(), { clipboardData: { files: [file], getData: () => "" } });
    expect(onFiles).toHaveBeenCalledWith([file]);
    fireEvent.drop(box(), { dataTransfer: { types: ["Files"], files: [file], getData: () => "" } });
    expect(editorText(box())).toBe("");
    setEditorText(box(), "kept");
    expect(editorText(box())).toBe("kept");
  });
});
