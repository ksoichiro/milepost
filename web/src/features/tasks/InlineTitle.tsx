import { useEffect, useRef, type KeyboardEvent } from "react";

type Props = {
  title: string;
  editing: boolean;
  className?: string;
  onStart(): void;
  onSave(title: string): void;
  onCancel(): void;
};

export function InlineTitle({ title, editing, className, onStart, onSave, onCancel }: Props) {
  const inputRef = useRef<HTMLInputElement>(null);
  // Enter and Escape end the edit and the input then unmounts, which blurs it;
  // that blur must not save a second time.
  const finished = useRef(false);

  useEffect(() => {
    if (!editing) return;
    finished.current = false;
    inputRef.current?.focus();
    inputRef.current?.select();
  }, [editing]);

  function finish(save: boolean) {
    if (finished.current) return;
    finished.current = true;
    const next = inputRef.current?.value.trim() ?? "";
    // An empty or unchanged title is not a change.
    if (save && next !== "" && next !== title) onSave(next);
    else onCancel();
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    // Enter or Escape during IME composition confirms or cancels the
    // conversion, not the edit. A key the drag guard already handled is not
    // handled again.
    if (event.nativeEvent.isComposing || event.defaultPrevented) return;
    if (event.key === "Enter") finish(true);
    else if (event.key === "Escape") finish(false);
    else return;
    // The key ended the edit; the row (Enter opens) and the list (Escape
    // closes the detail) must not act on it too.
    event.preventDefault();
    event.stopPropagation();
  }

  if (!editing) {
    return (
      <span
        className={className}
        onDoubleClick={(event) => {
          // A double click elsewhere on the row opens the detail; on the
          // title it edits in place instead.
          event.stopPropagation();
          onStart();
        }}
      >
        {title}
      </span>
    );
  }
  return (
    <input
      ref={inputRef}
      className={className}
      aria-label="Title"
      defaultValue={title}
      onKeyDown={onKeyDown}
      onBlur={() => finish(true)}
      onClick={(event) => event.stopPropagation()}
      onDoubleClick={(event) => event.stopPropagation()}
    />
  );
}
