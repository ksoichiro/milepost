import { Sparkles } from "lucide-react";
import {
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
} from "react";
import { ApiError } from "../../api/client";
import { applySuggestion, noFilterLookups, suggest, type FilterLookups } from "./filterSuggest";
import { taskListGroups, type TaskListGroup, type TaskListSearch } from "./search";
import styles from "./TaskListToolbar.module.css";

const filterDebounceMs = 200;

const groupLabels: Record<TaskListGroup, string> = {
  priority: "Priority",
  status: "Status",
  milestone: "Milestone",
};

type Props = {
  q: string;
  group: TaskListGroup;
  done: boolean;
  doneDisabled: boolean;
  // Tasks on screen; the count is left out until the list has loaded.
  count?: number;
  // Finished tasks the toggle keeps out of the list; never set when the
  // filter decides about finished tasks.
  hiddenFinished?: number;
  // The list is limited to an AI search's picks.
  aiPicked?: boolean;
  // The task list query's error; only a rejected filter is shown here.
  error: unknown;
  // Names offered after label:, status:, type: and milestone:.
  lookups?: FilterLookups;
  onChange(patch: Partial<TaskListSearch>): void;
  // The AI search button, shown when given; pressed while its row is open.
  aiOpen?: boolean;
  onAiSearch?(): void;
};

// The server answers 400 for filter syntax and 422 for a well-formed filter
// it cannot apply; both mean "fix the filter".
function filterError(error: unknown): string | null {
  return error instanceof ApiError && (error.status === 400 || error.status === 422)
    ? error.detail
    : null;
}

export function TaskListToolbar({
  q,
  group,
  done,
  doneDisabled,
  count,
  hiddenFinished = 0,
  aiPicked = false,
  error,
  lookups = noFilterLookups,
  onChange,
  aiOpen = false,
  onAiSearch,
}: Props) {
  const [draft, setDraft] = useState(q);
  const [syncedQ, setSyncedQ] = useState(q);
  const [sent, setSent] = useState<string | null>(null);
  // The URL can change under the field (back button, a shortcut); the field
  // then shows the new value. The echo of a value this field sent is not such
  // a change: the user may have typed on since, and that text must stay.
  if (q !== syncedQ) {
    setSyncedQ(q);
    if (q === sent) setSent(null);
    else setDraft(q);
  }

  useEffect(() => {
    if (draft === q) return;
    const timer = setTimeout(() => {
      setSent(draft);
      onChange({ q: draft });
    }, filterDebounceMs);
    return () => clearTimeout(timer);
  }, [draft, q, onChange]);

  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const [caret, setCaret] = useState(0);
  const [focused, setFocused] = useState(false);
  // Escape closes the list until the text changes again.
  const [closed, setClosed] = useState(false);
  // The highlighted candidate is kept by its token, so it is dropped when the
  // caret moves and the list changes under it.
  const [highlight, setHighlight] = useState<string | null>(null);
  const pendingCaret = useRef<number | null>(null);
  const [anchor, setAnchor] = useState<{ top: number; left: number } | null>(null);

  const suggestions = useMemo(() => suggest(draft, caret, lookups), [draft, caret, lookups]);
  const open = focused && !closed && suggestions !== null;
  const activeIndex = open ? suggestions.items.findIndex((item) => item.token === highlight) : -1;

  // A chosen candidate rewrites the text, which moves the caret to the end;
  // put it back after the inserted token. It runs after every render, so a
  // pick that leaves the text unchanged restores the caret too.
  useLayoutEffect(() => {
    if (pendingCaret.current === null) return;
    inputRef.current?.setSelectionRange(pendingCaret.current, pendingCaret.current);
    pendingCaret.current = null;
  });

  // The list is fixed (the toolbar scrolls sideways and would clip an
  // absolute one), so it is placed from the box's own position.
  useLayoutEffect(() => {
    function measure() {
      const rect = open ? inputRef.current?.getBoundingClientRect() : undefined;
      setAnchor((prev) => {
        const next = rect ? { top: rect.bottom, left: rect.left } : null;
        return prev?.top === next?.top && prev?.left === next?.left ? prev : next;
      });
    }
    measure();
    if (!open) return;
    // A page scroll, a sideways scroll of the toolbar or a resize (a phone
    // turned) moves the box under the fixed list.
    window.addEventListener("scroll", measure, true);
    window.addEventListener("resize", measure);
    return () => {
      window.removeEventListener("scroll", measure, true);
      window.removeEventListener("resize", measure);
    };
  }, [open, draft]);

  function pick(index: number) {
    const item = suggestions?.items[index];
    if (suggestions === null || item === undefined) return;
    const result = applySuggestion(draft, suggestions, item);
    pendingCaret.current = result.caret;
    setDraft(result.text);
    setCaret(result.caret);
    setHighlight(null);
    setClosed(false);
    inputRef.current?.focus();
  }

  function onFilterKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    // Keys of an IME composition belong to the conversion, not to the list.
    if (event.nativeEvent.isComposing) return;
    if (open) {
      const count = suggestions.items.length;
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        const step = event.key === "ArrowDown" ? 1 : -1;
        const index =
          activeIndex === -1 ? (step === 1 ? 0 : count - 1) : (activeIndex + step + count) % count;
        setHighlight(suggestions.items[index]?.token ?? null);
        return;
      }
      if (event.key === "Escape") {
        // The list closes first: Escape must not also reach the shortcuts
        // that act on it (leaving the filter box).
        event.preventDefault();
        event.stopPropagation();
        setClosed(true);
        return;
      }
      // Tab moves on as usual while a key is still being typed, because a
      // plain word ("p") also matches keys.
      const takesTab = activeIndex !== -1 || suggestions.items[0]?.kind === "value";
      if (event.key === "Tab" && !event.shiftKey && takesTab) {
        event.preventDefault();
        pick(activeIndex === -1 ? 0 : activeIndex);
        return;
      }
      if (event.key === "Enter" && activeIndex !== -1) {
        event.preventDefault();
        pick(activeIndex);
        return;
      }
    }
    if (event.key === "Enter" && draft !== q) {
      event.preventDefault();
      setSent(draft);
      onChange({ q: draft });
    }
  }

  const message = filterError(error);

  return (
    <div className={styles.toolbar}>
      <div className={styles.filter}>
        <input
          type="search"
          aria-label="Filter"
          placeholder="Filter, e.g. priority:P0 type:Feature"
          className={styles.input}
          data-shortcut="filter"
          aria-invalid={message !== null || undefined}
          aria-describedby={message !== null ? "task-filter-error" : undefined}
          aria-autocomplete="list"
          aria-controls={open ? listId : undefined}
          aria-activedescendant={activeIndex === -1 ? undefined : `${listId}-${activeIndex}`}
          ref={inputRef}
          value={draft}
          onChange={(event) => {
            setDraft(event.target.value);
            setCaret(event.target.selectionStart ?? event.target.value.length);
            setClosed(false);
            setHighlight(null);
          }}
          onSelect={(event) => setCaret(event.currentTarget.selectionStart ?? 0)}
          onFocus={() => setFocused(true)}
          onBlur={() => setFocused(false)}
          onKeyDown={onFilterKeyDown}
          spellCheck={false}
          autoComplete="off"
        />
        {open && (
          <ul
            id={listId}
            role="listbox"
            aria-label="Filter suggestions"
            className={styles.suggestions}
            style={anchor ?? undefined}
            // Also for the scrollbar of the list: a blur would close it.
            onMouseDown={(event) => event.preventDefault()}
          >
            {suggestions.items.map((item, index) => (
              <li
                key={item.token}
                id={`${listId}-${index}`}
                role="option"
                aria-selected={index === activeIndex}
                className={styles.suggestion}
                // Keeps the focus in the box, so choosing does not blur it first.
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => pick(index)}
              >
                {item.label}
              </li>
            ))}
          </ul>
        )}
        {message !== null && (
          <p id="task-filter-error" role="alert" className={styles.error}>
            {message}
          </p>
        )}
      </div>
      {onAiSearch && (
        <button
          type="button"
          className={styles.ai}
          aria-pressed={aiOpen}
          title="Describe the tasks to find in your own words"
          onClick={onAiSearch}
        >
          <Sparkles size={16} aria-hidden />
          AI search
        </button>
      )}
      <div role="group" aria-label="Group by" className={styles.segmented}>
        {taskListGroups.map((mode) => (
          <button
            key={mode}
            type="button"
            aria-pressed={group === mode}
            className={styles.segment}
            onClick={() => onChange({ group: mode })}
          >
            {groupLabels[mode]}
          </button>
        ))}
      </div>
      <label
        className={styles.toggle}
        title={
          doneDisabled ? "The filter already decides whether finished tasks are shown" : undefined
        }
      >
        <input
          type="checkbox"
          checked={done}
          disabled={doneDisabled}
          onChange={(event) => onChange({ done: event.target.checked })}
        />
        Show finished
      </label>
      {count !== undefined && (
        <span className={styles.count} data-testid="task-count">
          {count}{" "}
          {aiPicked ? (count === 1 ? "AI pick" : "AI picks") : count === 1 ? "task" : "tasks"}
          {!doneDisabled && hiddenFinished > 0 && (
            <>
              {" · "}
              <button
                type="button"
                className={styles.hidden}
                title="Show finished tasks"
                onClick={() => onChange({ done: true })}
              >
                {hiddenFinished} finished hidden
              </button>
            </>
          )}
        </span>
      )}
    </div>
  );
}
