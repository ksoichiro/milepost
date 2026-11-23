import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { Annotation, Compartment, EditorState, Prec } from "@codemirror/state";
import { EditorView, keymap, placeholder as placeholderExtension } from "@codemirror/view";
import { useParams, useRouter } from "@tanstack/react-router";
import { useContext, useEffect, useRef } from "react";
import { createRoot } from "react-dom/client";
import { Markdown } from "../task-detail/Markdown";
import { RepoUrlContext } from "../task-detail/repoUrlContext";
import {
  focusTracking,
  livePreview,
  livePreviewOptions,
  type LivePreviewOptions,
} from "./livePreview";
import { focusEndEvent } from "./focusEnd";
import styles from "./MarkdownEditor.module.css";

export type MarkdownEditorProps = {
  value: string;
  onChange(value: string): void;
  label: string;
  placeholder?: string;
  shortcut?: string;
  // Plain Markdown without the live preview.
  source?: boolean;
  autoFocus?: boolean;
  // Cmd/Ctrl+Enter. Without it the key inserts a blank line.
  onSubmit?(): void;
  // Escape outside IME composition. The default leaves the field.
  onEscape?(): void;
  // Pasted image files. Plain text keeps its default paste.
  onFiles?(files: File[]): void;
  className?: string;
};

// Marks a change that came from the value prop, so it is not echoed back.
const external = Annotation.define<boolean>();

// Some tests and previews render outside a router. Then there is no current
// project, so task IDs stay plain text, as in Markdown.
export function MarkdownEditor(props: MarkdownEditorProps) {
  const router = useRouter({ warn: false });
  if (!router) return <LiveEditor {...props} />;
  return <RoutedEditor {...props} />;
}

function RoutedEditor(props: MarkdownEditorProps) {
  const { prefix } = useParams({ strict: false });
  const router = useRouter();
  return (
    <LiveEditor
      {...props}
      prefix={prefix}
      openTask={(id) => {
        if (prefix === undefined) return;
        void router.navigate({ to: "/p/$prefix/tasks/$id", params: { prefix, id } });
      }}
    />
  );
}

function renderBlockWith(
  repoUrl: string | undefined,
  prefix: string | undefined,
  openTask: (id: string) => void,
): LivePreviewOptions["renderBlock"] {
  return (source, dom) => {
    const root = createRoot(dom);
    root.render(
      <RepoUrlContext.Provider value={repoUrl}>
        <Markdown taskPrefix={prefix} onTaskClick={openTask}>
          {source}
        </Markdown>
      </RepoUrlContext.Provider>,
    );
    // CodeMirror drops widgets during its own updates, which can run inside a
    // React commit; unmounting a root synchronously there is refused.
    return () => queueMicrotask(() => root.unmount());
  };
}

function LiveEditor({
  value,
  onChange,
  label,
  placeholder,
  shortcut,
  source = false,
  autoFocus = false,
  onSubmit,
  onEscape,
  onFiles,
  className,
  prefix,
  openTask,
}: MarkdownEditorProps & { prefix?: string; openTask?(id: string): void }) {
  const hostRef = useRef<HTMLDivElement>(null);
  const viewRef = useRef<EditorView | null>(null);
  const repoUrl = useContext(RepoUrlContext);
  // Handlers change every render; the editor reads the latest through a ref.
  const handlers = useRef({ onChange, onSubmit, onEscape, onFiles, openTask });
  useEffect(() => {
    handlers.current = { onChange, onSubmit, onEscape, onFiles, openTask };
  });
  const preview = useRef(new Compartment());
  const options = useRef(new Compartment());
  const attrs = useRef(new Compartment());
  const initial = useRef({
    value,
    source,
    autoFocus,
    label,
    placeholder,
    shortcut,
    prefix,
    repoUrl,
  });

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    const start = initial.current;
    const view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc: start.value,
        extensions: [
          Prec.highest(
            keymap.of([
              {
                key: "Mod-Enter",
                run: () => {
                  const submit = handlers.current.onSubmit;
                  if (!submit) return false;
                  submit();
                  return true;
                },
              },
            ]),
          ),
          Prec.highest(
            EditorView.domEventHandlers({
              keydown(event, view) {
                // Escape during IME composition cancels the conversion.
                if (event.key !== "Escape" || event.isComposing || view.composing) return false;
                if (event.defaultPrevented) return false;
                event.preventDefault();
                // The detail closes on Escape; this one only leaves the field.
                event.stopPropagation();
                const escape = handlers.current.onEscape;
                if (escape) escape();
                else view.contentDOM.blur();
                return true;
              },
              paste(event) {
                const files = Array.from(event.clipboardData?.files ?? []);
                if (files.length === 0 || !handlers.current.onFiles) return false;
                event.preventDefault();
                handlers.current.onFiles(files);
                return true;
              },
              // CodeMirror inserts the text of a dropped file. Image drops are
              // attachments, handled by the surrounding element.
              drop(event) {
                return Array.from(event.dataTransfer?.types ?? []).includes("Files");
              },
              pointerdown(event, view) {
                if (event.pointerType !== "touch" || view.hasFocus) return false;
                const target = (event.target as HTMLElement | null)?.closest<HTMLElement>(
                  "[data-href], [data-task], .cm-md-block a",
                );
                if (!target) return false;
                const anchor = target instanceof HTMLAnchorElement ? target : null;
                const task =
                  target.dataset.task ??
                  (anchor && anchor.target !== "_blank"
                    ? decodeURIComponent(new URL(anchor.href).pathname.split("/").pop() ?? "")
                    : undefined);
                const href =
                  target.dataset.href ?? (anchor?.target === "_blank" ? anchor.href : undefined);
                if (!task && !href) return false;
                event.preventDefault();
                if (task) handlers.current.openTask?.(task);
                else if (href) window.open(href, "_blank", "noopener,noreferrer");
                return true;
              },
              mousedown(event) {
                if (!(event.metaKey || event.ctrlKey)) return false;
                const target = (event.target as HTMLElement | null)?.closest<HTMLElement>(
                  "[data-href], [data-task]",
                );
                if (!target) return false;
                event.preventDefault();
                const task = target.dataset.task;
                if (task !== undefined) handlers.current.openTask?.(task);
                else if (target.dataset.href) {
                  window.open(target.dataset.href, "_blank", "noopener,noreferrer");
                }
                return true;
              },
            }),
          ),
          history(),
          keymap.of([...defaultKeymap, ...historyKeymap]),
          EditorView.lineWrapping,
          focusTracking,
          attrs.current.of(attributes(start)),
          options.current.of(
            livePreviewOptions.of({
              prefix: start.prefix,
              repoUrl: start.repoUrl,
              renderBlock: renderBlockWith(start.repoUrl, start.prefix, (id) =>
                handlers.current.openTask?.(id),
              ),
            }),
          ),
          preview.current.of(start.source ? [] : livePreview()),
          EditorView.updateListener.of((update) => {
            if (!update.docChanged) return;
            if (update.transactions.every((tr) => tr.annotation(external))) return;
            handlers.current.onChange(update.state.doc.toString());
          }),
        ],
      }),
    });
    viewRef.current = view;
    const focusEnd = () => {
      view.focus();
      view.dispatch({ selection: { anchor: view.state.doc.length }, scrollIntoView: true });
    };
    view.contentDOM.addEventListener(focusEndEvent, focusEnd);
    if (start.autoFocus) focusEnd();
    return () => {
      view.contentDOM.removeEventListener(focusEndEvent, focusEnd);
      view.destroy();
      viewRef.current = null;
    };
  }, []);

  // A change from outside (an Open questions answer, a background refresh)
  // replaces only the part that differs, so the cursor stays where it was.
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    const current = view.state.doc.toString();
    if (current === value) return;
    let start = 0;
    while (start < current.length && start < value.length && current[start] === value[start])
      start++;
    let end = 0;
    while (
      end < current.length - start &&
      end < value.length - start &&
      current[current.length - 1 - end] === value[value.length - 1 - end]
    ) {
      end++;
    }
    view.dispatch({
      changes: {
        from: start,
        to: current.length - end,
        insert: value.slice(start, value.length - end),
      },
      annotations: external.of(true),
    });
  }, [value]);

  useEffect(() => {
    viewRef.current?.dispatch({
      effects: preview.current.reconfigure(source ? [] : livePreview()),
    });
  }, [source]);

  useEffect(() => {
    viewRef.current?.dispatch({
      effects: options.current.reconfigure(
        livePreviewOptions.of({
          prefix,
          repoUrl,
          renderBlock: renderBlockWith(repoUrl, prefix, (id) => handlers.current.openTask?.(id)),
        }),
      ),
    });
  }, [prefix, repoUrl]);

  useEffect(() => {
    viewRef.current?.dispatch({
      effects: attrs.current.reconfigure(attributes({ label, placeholder, shortcut })),
    });
  }, [label, placeholder, shortcut]);

  return (
    <div
      ref={hostRef}
      className={`${styles.editor} ${className ?? ""}`.trim()}
      data-source={source ? "" : undefined}
    />
  );
}

function attributes({
  label,
  placeholder,
  shortcut,
}: {
  label: string;
  placeholder?: string;
  shortcut?: string;
}) {
  return [
    EditorView.contentAttributes.of({
      "aria-label": label,
      ...(shortcut ? { "data-shortcut": shortcut } : {}),
    }),
    placeholder ? placeholderExtension(placeholder) : [],
  ];
}
