import { useRef, type KeyboardEvent } from "react";
import type { Group } from "./grouping";
import styles from "./NewTaskRow.module.css";

type Props = {
  group: Group;
  // Resolves once the create finished; the parent closes the row on success
  // and leaves it open on failure so the typed title is not lost.
  onSubmit(title: string): Promise<void>;
  onCancel(): void;
};

export function NewTaskRow({ group, onSubmit, onCancel }: Props) {
  const inputRef = useRef<HTMLInputElement>(null);
  // A second Enter while the request is in flight must not create a
  // duplicate, and the blur of a row being submitted must not cancel it.
  const busy = useRef(false);

  async function submit() {
    const title = inputRef.current?.value.trim() ?? "";
    if (title === "" || busy.current) return;
    busy.current = true;
    try {
      await onSubmit(title);
    } finally {
      busy.current = false;
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    // Enter or Escape during IME composition confirms or cancels the
    // conversion, not the new task. A key the drag guard already handled is
    // not handled again.
    if (event.nativeEvent.isComposing || event.defaultPrevented) return;
    if (event.key === "Enter") void submit();
    else if (event.key === "Escape") onCancel();
    else return;
    // The row owns these keys: Enter must not open a task and Escape must not
    // close the detail behind it.
    event.preventDefault();
    event.stopPropagation();
  }

  return (
    <div className={styles.row}>
      <input
        ref={inputRef}
        className={styles.input}
        aria-label={`New task in ${group.label}`}
        placeholder="New task title"
        autoFocus
        onKeyDown={onKeyDown}
        onBlur={() => {
          // Text is kept on blur, only an empty row is dropped.
          if (!busy.current && (inputRef.current?.value.trim() ?? "") === "") onCancel();
        }}
      />
    </div>
  );
}
