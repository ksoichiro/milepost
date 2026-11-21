import {
  Facet,
  StateEffect,
  StateField,
  type EditorState,
  type Extension,
  type Range,
} from "@codemirror/state";
import { Decoration, EditorView, WidgetType, type DecorationSet } from "@codemirror/view";
import type { SyntaxNodeRef, Tree } from "@lezer/common";
import { GFM, parser as baseParser } from "@lezer/markdown";
import { taskIdPattern } from "../task-detail/remarkTaskLinks";

const parser = baseParser.configure(GFM);

export type LivePreviewOptions = {
  // The current project, whose task IDs become links. Absent outside a router.
  prefix?: string;
  // https://github.com/<owner>/<repo>, for #123 pull request links.
  repoUrl?: string;
  // Draws a Markdown block (fenced code, a table, the Original text fold)
  // into dom the way the read-only views do, and returns its cleanup.
  renderBlock(source: string, dom: HTMLElement): () => void;
};

export const livePreviewOptions = Facet.define<LivePreviewOptions, LivePreviewOptions>({
  combine: (values) => values[values.length - 1] ?? { renderBlock: () => () => {} },
});

const setFocused = StateEffect.define<boolean>();

// The selection only reveals source while the editor has focus: an editor
// the owner is not typing in reads as rendered Markdown throughout.
const focusedField = StateField.define<boolean>({
  create: () => false,
  update(value, tr) {
    for (const effect of tr.effects) if (effect.is(setFocused)) return effect.value;
    return value;
  },
});

const treeField = StateField.define<Tree>({
  create: (state) => parser.parse(state.doc.toString()),
  update: (tree, tr) => (tr.docChanged ? parser.parse(tr.state.doc.toString()) : tree),
});

const opener = "<details>\n<summary>Original text</summary>";
const closer = "</details>";

// Links carry their target in data attributes; the editor opens them on
// Cmd/Ctrl+click (see MarkdownEditor).
export const linkTitle = "Cmd/Ctrl+click to open";

function linkMark(attributes: Record<string, string>) {
  return Decoration.mark({
    class: "cm-md-link",
    attributes: { ...attributes, title: linkTitle },
  });
}

const hidden = Decoration.replace({});

// A list marker drawn in the hanging space before the item's text: a bullet,
// the number of an ordered item, or nothing before a task checkbox.
class ListMarkWidget extends WidgetType {
  readonly text: string;
  readonly bullet: boolean;
  constructor(text: string, bullet: boolean) {
    super();
    this.text = text;
    this.bullet = bullet;
  }
  eq(other: ListMarkWidget) {
    return other.text === this.text && other.bullet === this.bullet;
  }
  toDOM() {
    const span = document.createElement("span");
    span.className = this.bullet ? "cm-md-list-mark cm-md-bullet" : "cm-md-list-mark";
    span.textContent = this.text;
    return span;
  }
}

class CheckboxWidget extends WidgetType {
  readonly checked: boolean;
  readonly pos: number;
  constructor(checked: boolean, pos: number) {
    super();
    this.checked = checked;
    this.pos = pos;
  }
  eq(other: CheckboxWidget) {
    return other.checked === this.checked && other.pos === this.pos;
  }
  toDOM(view: EditorView) {
    const box = document.createElement("input");
    box.type = "checkbox";
    box.className = "cm-md-checkbox";
    box.checked = this.checked;
    box.setAttribute("aria-label", this.checked ? "Done item" : "Open item");
    box.addEventListener("mousedown", (event) => event.preventDefault());
    box.addEventListener("click", (event) => {
      event.preventDefault();
      // The character between the brackets is the state.
      view.dispatch({
        changes: { from: this.pos + 1, to: this.pos + 2, insert: this.checked ? " " : "x" },
        userEvent: "input",
      });
    });
    return box;
  }
  ignoreEvent() {
    return true;
  }
}

class LinkTextWidget extends WidgetType {
  readonly label: string;
  readonly href: string;
  constructor(label: string, href: string) {
    super();
    this.label = label;
    this.href = href;
  }
  eq(other: LinkTextWidget) {
    return other.label === this.label && other.href === this.href;
  }
  toDOM() {
    const span = document.createElement("span");
    span.className = "cm-md-link";
    span.dataset.href = this.href;
    span.title = linkTitle;
    span.textContent = this.label;
    return span;
  }
  ignoreEvent() {
    return false;
  }
}

// A Markdown block drawn by the read-only renderer while the selection is
// outside it.
class BlockWidget extends WidgetType {
  readonly source: string;
  readonly options: LivePreviewOptions;
  constructor(source: string, options: LivePreviewOptions) {
    super();
    this.source = source;
    this.options = options;
  }
  eq(other: BlockWidget) {
    return (
      other.source === this.source &&
      other.options.renderBlock === this.options.renderBlock &&
      other.options.prefix === this.options.prefix &&
      other.options.repoUrl === this.options.repoUrl
    );
  }
  toDOM(view: EditorView) {
    const dom = document.createElement("div");
    dom.className = "cm-md-block";
    const cleanup = this.options.renderBlock(this.source, dom);
    // The rendered block changes height after it mounts and when the fold
    // opens; CodeMirror only measures on its own updates.
    const observer = new ResizeObserver(() => view.requestMeasure());
    observer.observe(dom);
    dom.addEventListener("toggle", () => view.requestMeasure(), true);
    // A plain click on a link places the cursor (the block opens as source)
    // instead of following it, as everywhere else in the editor.
    dom.addEventListener(
      "click",
      (event) => {
        const target = event.target as HTMLElement | null;
        const anchor = target?.closest("a");
        if (anchor && !(event.metaKey || event.ctrlKey)) event.preventDefault();
      },
      true,
    );
    cleanups.set(dom, () => {
      observer.disconnect();
      cleanup();
    });
    return dom;
  }
  destroy(dom: HTMLElement) {
    cleanups.get(dom)?.();
    cleanups.delete(dom);
  }
  ignoreEvent(event: Event) {
    const target = event.target as HTMLElement | null;
    // The fold's summary opens and closes it, and a modified click on a link
    // follows it. Everything else moves the cursor into the block.
    if (target?.closest("summary")) return true;
    if (event instanceof MouseEvent && (event.metaKey || event.ctrlKey) && target?.closest("a")) {
      return true;
    }
    return false;
  }
}

const cleanups = new WeakMap<HTMLElement, () => void>();

type Block = { from: number; to: number };

// The lines the selection touches, by number. None without focus.
function activeLines(state: EditorState): Set<number> {
  const lines = new Set<number>();
  if (!state.field(focusedField)) return lines;
  for (const range of state.selection.ranges) {
    const first = state.doc.lineAt(range.from).number;
    const last = state.doc.lineAt(range.to).number;
    for (let n = first; n <= last; n++) lines.add(n);
  }
  return lines;
}

// Top-level blocks drawn whole: fenced code, tables and the server's Original
// text fold (matched as remarkOriginalFold does, nested folds included).
function findBlocks(state: EditorState, tree: Tree): Block[] {
  const blocks: Block[] = [];
  const open: number[] = [];
  const cursor = tree.topNode.cursor();
  if (!cursor.firstChild()) return blocks;
  do {
    const text = state.doc.sliceString(cursor.from, cursor.to).trim();
    if (cursor.name === "HTMLBlock" && text === opener) {
      open.push(cursor.from);
    } else if (cursor.name === "HTMLBlock" && text === closer && open.length > 0) {
      const from = open.pop() ?? cursor.from;
      if (open.length === 0) blocks.push({ from, to: cursor.to });
    } else if (open.length === 0 && (cursor.name === "FencedCode" || cursor.name === "Table")) {
      blocks.push({ from: cursor.from, to: cursor.to });
    }
  } while (cursor.nextSibling());
  return blocks;
}

function lineSpan(state: EditorState, from: number, to: number): [number, number] {
  return [state.doc.lineAt(from).number, state.doc.lineAt(to).number];
}

function touches(lines: Set<number>, [first, last]: [number, number]): boolean {
  for (let n = first; n <= last; n++) if (lines.has(n)) return true;
  return false;
}

const headingLevel = /^(?:ATXHeading|SetextHeading)(\d)$/;
const inlineStyles: Record<string, string> = {
  StrongEmphasis: "cm-md-strong",
  Emphasis: "cm-md-em",
  Strikethrough: "cm-md-strike",
  InlineCode: "cm-md-code",
};
const hiddenMarks = new Set(["EmphasisMark", "StrikethroughMark"]);
// A task ID or a pull request number here is not a link.
const noAutoLink = new Set([
  "Link",
  "Image",
  "Autolink",
  "URL",
  "FencedCode",
  "CodeBlock",
  "HTMLBlock",
  "LinkReference",
  "HTMLTag",
]);
// The indentation each list level adds, as Markdown.module.css sets it.
const listIndent: Record<string, number> = { BulletList: 1.5, OrderedList: 2 };

type ListLine = {
  // Left padding of the line and the width the marker hangs in, in em.
  indent: number;
  hang: number;
  marker: boolean;
  // The source column of the item's text, the most indentation hidden.
  content: number;
};

const prPattern = /(?<![A-Za-z0-9])#\d+(?![A-Za-z0-9])/g;

function childText(state: EditorState, node: SyntaxNodeRef, name: string): string | undefined {
  const child = node.node.getChild(name);
  return child ? state.doc.sliceString(child.from, child.to) : undefined;
}

export function buildDecorations(state: EditorState): DecorationSet {
  const tree = state.field(treeField);
  const options = state.facet(livePreviewOptions);
  const lines = activeLines(state);
  const decorations: Range<Decoration>[] = [];
  const blocks = findBlocks(state, tree);
  const shown: Block[] = [];

  for (const block of blocks) {
    const span = lineSpan(state, block.from, block.to);
    if (touches(lines, span)) continue;
    const from = state.doc.line(span[0]).from;
    const to = state.doc.line(span[1]).to;
    shown.push({ from, to });
    decorations.push(
      Decoration.replace({
        block: true,
        widget: new BlockWidget(state.doc.sliceString(from, to), options),
      }).range(from, to),
    );
  }
  const inBlock = (pos: number) => shown.some((block) => pos >= block.from && pos <= block.to);
  const active = (pos: number) => lines.has(state.doc.lineAt(pos).number);
  // Each line of a list item by number. The tree is walked outside in, so a
  // nested item replaces the entries of the item around it.
  const listLines = new Map<number, ListLine>();

  tree.iterate({
    enter(node) {
      if (node.name === "Document") return;
      if (inBlock(node.from)) return false;
      const name = node.name;
      const heading = headingLevel.exec(name);
      if (heading) {
        decorations.push(
          Decoration.line({ class: `cm-md-h${heading[1]}` }).range(
            state.doc.lineAt(node.from).from,
          ),
        );
        return;
      }
      if (name === "FencedCode" || name === "CodeBlock") {
        const [first, last] = lineSpan(state, node.from, node.to);
        for (let n = first; n <= last; n++) {
          decorations.push(
            Decoration.line({ class: "cm-md-codeblock" }).range(state.doc.line(n).from),
          );
        }
        return false;
      }
      if (name === "ListItem") {
        let indent = 0;
        for (let list = node.node.parent; list; list = list.parent) {
          indent += listIndent[list.name] ?? 0;
        }
        const hang = listIndent[node.node.parent?.name ?? ""] ?? 0;
        const mark = node.node.getChild("ListMark");
        let content = 0;
        if (mark) {
          const line = state.doc.lineAt(mark.from);
          const spaces = /^ {0,4}/.exec(state.doc.sliceString(mark.to, line.to))?.[0].length ?? 0;
          content = mark.to - line.from + spaces;
        }
        const [first, last] = lineSpan(state, node.from, node.to);
        for (let n = first; n <= last; n++) {
          listLines.set(n, { indent, hang, marker: n === first, content });
        }
        return;
      }
      if (name === "Blockquote") {
        const [first, last] = lineSpan(state, node.from, node.to);
        for (let n = first; n <= last; n++) {
          decorations.push(Decoration.line({ class: "cm-md-quote" }).range(state.doc.line(n).from));
        }
        return;
      }
      const style = inlineStyles[name];
      if (style && node.to > node.from) {
        decorations.push(Decoration.mark({ class: style }).range(node.from, node.to));
      }
      const isActive = active(node.from);
      if (name === "HeaderMark") {
        if (isActive || node.node.parent?.name.startsWith("Setext")) return;
        // The space after "#" goes too, so the heading starts at its text.
        const next = state.doc.sliceString(node.to, node.to + 1);
        const prev = state.doc.sliceString(node.from - 1, node.from);
        if (next === " ") decorations.push(hidden.range(node.from, node.to + 1));
        else if (prev === " ") decorations.push(hidden.range(node.from - 1, node.to));
        else decorations.push(hidden.range(node.from, node.to));
        return;
      }
      if (
        hiddenMarks.has(name) ||
        (name === "CodeMark" && node.node.parent?.name === "InlineCode")
      ) {
        if (!isActive) decorations.push(hidden.range(node.from, node.to));
        return;
      }
      if (name === "QuoteMark") {
        if (isActive) return;
        const end = state.doc.sliceString(node.to, node.to + 1) === " " ? node.to + 1 : node.to;
        decorations.push(hidden.range(node.from, end));
        return;
      }
      if (name === "ListMark") {
        // The source indentation before the marker goes too: the line's
        // padding indents the item. Not when a quote mark comes first.
        const line = state.doc.lineAt(node.from);
        const from = /^[ \t]*$/.test(state.doc.sliceString(line.from, node.from))
          ? line.from
          : node.from;
        const end = state.doc.sliceString(node.to, node.to + 1) === " " ? node.to + 1 : node.to;
        if (isActive) {
          // The source marker takes the drawn marker's place, so the text
          // stays put when the cursor enters the line.
          decorations.push(Decoration.mark({ class: "cm-md-list-mark" }).range(from, end));
          return;
        }
        const marker = state.doc.sliceString(node.from, end);
        // A task item shows only its checkbox, as GitHub draws it.
        const widget =
          node.node.nextSibling?.name === "Task"
            ? new ListMarkWidget("", false)
            : node.node.parent?.parent?.name === "BulletList"
              ? new ListMarkWidget(marker.replace(/^[-+*]/, "•"), true)
              : new ListMarkWidget(marker, false);
        decorations.push(Decoration.replace({ widget }).range(from, end));
        return;
      }
      if (name === "TaskMarker") {
        if (isActive) return;
        const checked = /x/i.test(state.doc.sliceString(node.from, node.to));
        decorations.push(
          Decoration.replace({ widget: new CheckboxWidget(checked, node.from) }).range(
            node.from,
            node.to,
          ),
        );
        return;
      }
      if (name === "HorizontalRule") {
        decorations.push(
          Decoration.line({ class: "cm-md-hr" }).range(state.doc.lineAt(node.from).from),
        );
        if (!isActive) decorations.push(hidden.range(node.from, node.to));
        return;
      }
      if (name === "Link" || name === "Image") return linkDecorations(node, name, isActive);
      if (name === "Autolink") {
        const url = childText(state, node, "URL");
        if (url !== undefined) {
          decorations.push(linkMark({ "data-href": url }).range(node.from, node.to));
        }
        if (!isActive) {
          for (const mark of node.node.getChildren("LinkMark")) {
            decorations.push(hidden.range(mark.from, mark.to));
          }
        }
        return false;
      }
      if (name === "URL") {
        // A bare URL; one inside a link is handled with the link.
        const url = state.doc.sliceString(node.from, node.to);
        decorations.push(linkMark({ "data-href": url }).range(node.from, node.to));
        return false;
      }
      return;
    },
  });

  function linkDecorations(node: SyntaxNodeRef, name: string, isActive: boolean): false | void {
    const marks = node.node.getChildren("LinkMark");
    const url = childText(state, node, "URL");
    const textFrom = marks[0]?.to ?? node.from;
    const textTo = marks[1]?.from ?? node.to;
    if (name === "Image") {
      if (isActive || url === undefined) return false;
      const alt = state.doc.sliceString(textFrom, textTo);
      decorations.push(
        Decoration.replace({ widget: new LinkTextWidget(alt || url, url) }).range(
          node.from,
          node.to,
        ),
      );
      return false;
    }
    if (url !== undefined && textTo > textFrom) {
      decorations.push(linkMark({ "data-href": url }).range(textFrom, textTo));
    } else if (textTo > textFrom) {
      decorations.push(Decoration.mark({ class: "cm-md-link" }).range(textFrom, textTo));
    }
    if (!isActive && marks[0] && marks[1]) {
      decorations.push(hidden.range(marks[0].from, marks[0].to));
      decorations.push(hidden.range(marks[1].from, node.to));
    }
    return;
  }

  for (const [n, item] of listLines) {
    const line = state.doc.line(n);
    decorations.push(
      Decoration.line({
        class: item.marker ? "cm-md-list cm-md-list-marker" : "cm-md-list",
        attributes: { style: `--md-indent: ${item.indent}em; --md-hang: ${item.hang}em` },
      }).range(line.from),
    );
    // A continuation line's source indentation, up to the item's text.
    if (!item.marker && !lines.has(n)) {
      const spaces = Math.min(/^[ \t]*/.exec(line.text)?.[0].length ?? 0, item.content);
      if (spaces > 0) decorations.push(hidden.range(line.from, line.from + spaces));
    }
  }

  addReferenceLinks(state, tree, options, inBlock, decorations);
  return Decoration.set(decorations, true);
}

// Task IDs and #123 with the rules of remarkTaskLinks and remarkPrLinks: not
// in links or code, except inline code that is exactly the reference.
function addReferenceLinks(
  state: EditorState,
  tree: Tree,
  options: LivePreviewOptions,
  inBlock: (pos: number) => boolean,
  decorations: Range<Decoration>[],
) {
  const text = state.doc.toString();
  const patterns: [RegExp, (token: string) => Record<string, string>][] = [];
  if (options.prefix !== undefined) {
    patterns.push([taskIdPattern(options.prefix), (id) => ({ "data-task": id })]);
  }
  if (options.repoUrl) {
    const base = options.repoUrl.replace(/\/+$/, "");
    patterns.push([prPattern, (token) => ({ "data-href": `${base}/pull/${token.slice(1)}` })]);
  }
  for (const [pattern, attributes] of patterns) {
    for (const match of text.matchAll(pattern)) {
      const from = match.index;
      const to = from + match[0].length;
      if (inBlock(from)) continue;
      let linked = true;
      for (
        let node: ReturnType<Tree["resolveInner"]> | null = tree.resolveInner(from, 1);
        node;
        node = node.parent
      ) {
        if (noAutoLink.has(node.name)) {
          linked = false;
          break;
        }
        if (node.name === "InlineCode") {
          const inner = state.doc.sliceString(node.from, node.to).replace(/^`+|`+$/g, "");
          if (inner !== match[0]) linked = false;
          break;
        }
      }
      if (linked) decorations.push(linkMark(attributes(match[0])).range(from, to));
    }
  }
}

const decorationField = StateField.define<DecorationSet>({
  create: buildDecorations,
  update(value, tr) {
    const focusChanged = tr.effects.some((effect) => effect.is(setFocused));
    if (
      tr.docChanged ||
      tr.selection ||
      focusChanged ||
      tr.startState.facet(livePreviewOptions) !== tr.state.facet(livePreviewOptions)
    ) {
      return buildDecorations(tr.state);
    }
    return value;
  },
  provide: (field) => EditorView.decorations.from(field),
});

// Markers are only hidden on lines the cursor is not on, so the cursor never
// moves through a hidden range and no atomic ranges are needed.
export function livePreview(): Extension {
  return [treeField, decorationField];
}

// Kept outside the live preview so focus is known when it is switched on.
export const focusTracking: Extension = [
  focusedField,
  EditorView.focusChangeEffect.of((_state, focusing) => setFocused.of(focusing)),
];
