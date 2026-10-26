import { ArrowDown, ArrowUp, GripVertical, Star, X } from "lucide-react";
import { useState, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import type { components } from "../../api/schema";
import { AutosaveInput } from "../../components/AutosaveInput";
import { ReorderList } from "../../components/dnd/ReorderList";
import { useReorderRow } from "../../components/dnd/reorder";
import { ReplacePicker } from "./ReplacePicker";
import styles from "./SettingsScreen.module.css";

type Move = components["schemas"]["MoveInput"];

type Item = { id: string; name: string; rank: string; is_default: boolean };

type Props<T extends Item> = {
  label: string;
  items: T[];
  onRename(id: string, name: string): Promise<void>;
  onSetDefault(id: string): void;
  onMove(id: string, move: Move): void;
  // Rejects with ApiError 409 when tasks still use the item.
  onDelete(id: string, replaceWith?: string): Promise<void>;
  // Why the item cannot be deleted, or null when it can.
  deleteBlocked(item: T): string | null;
  renderExtra?(item: T): ReactNode;
};

// useReorderRow is per row, so the row <li> and its handle live in one
// component. The handle is passed to the content to place it.
function RankedItem({ id, children }: { id: string; children(handle: ReactNode): ReactNode }) {
  const { rowRef, handleRef, handleProps, dragging, dropSide } = useReorderRow(id);
  return (
    <li
      ref={rowRef}
      className={styles.item}
      data-dragging={dragging || undefined}
      data-drop-side={dropSide ?? undefined}
    >
      {children(
        <span ref={handleRef} className={styles.handle} aria-hidden="true" {...handleProps}>
          <GripVertical size={16} aria-hidden="true" />
        </span>,
      )}
    </li>
  );
}

export function RankedList<T extends Item>({
  label,
  items,
  onRename,
  onSetDefault,
  onMove,
  onDelete,
  deleteBlocked,
  renderExtra,
}: Props<T>) {
  const [pickerFor, setPickerFor] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function remove(id: string, replaceWith?: string) {
    setBusy(true);
    try {
      await onDelete(id, replaceWith);
      setPickerFor(null);
    } catch (error) {
      // Any other failure was already reported to the user.
      if (error instanceof ApiError && error.status === 409 && replaceWith === undefined) {
        setPickerFor(id);
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <ReorderList ids={items.map((item) => item.id)} onMove={onMove}>
      <ul className={styles.list} aria-label={label}>
        {items.map((item, index) => {
          const blocked = deleteBlocked(item);
          const previous = items[index - 1];
          const next = items[index + 1];
          return (
            <RankedItem key={item.id} id={item.id}>
              {(handle) => (
                <>
                  <div className={styles.itemRow}>
                    {handle}
                    <AutosaveInput
                      className={styles.nameInput}
                      label="Name"
                      value={item.name}
                      required
                      save={(name) => onRename(item.id, name)}
                    />
                    {renderExtra?.(item)}
                    <button
                      type="button"
                      className={styles.icon}
                      aria-label={item.is_default ? "Default" : "Set as default"}
                      aria-pressed={item.is_default}
                      disabled={item.is_default}
                      onClick={() => onSetDefault(item.id)}
                    >
                      <Star
                        size={14}
                        aria-hidden="true"
                        fill={item.is_default ? "currentColor" : "none"}
                      />
                    </button>
                    <button
                      type="button"
                      className={styles.icon}
                      aria-label="Move up"
                      disabled={previous === undefined}
                      onClick={() => previous && onMove(item.id, { before: previous.id })}
                    >
                      <ArrowUp size={14} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className={styles.icon}
                      aria-label="Move down"
                      disabled={next === undefined}
                      onClick={() => next && onMove(item.id, { after: next.id })}
                    >
                      <ArrowDown size={14} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className={styles.icon}
                      aria-label="Delete"
                      title={blocked ?? "Delete"}
                      disabled={blocked !== null || busy}
                      onClick={() => void remove(item.id)}
                    >
                      <X size={14} aria-hidden="true" />
                    </button>
                  </div>
                  {pickerFor === item.id && (
                    <ReplacePicker
                      options={items.filter((other) => other.id !== item.id)}
                      busy={busy}
                      onConfirm={(replaceWith) => void remove(item.id, replaceWith)}
                      onCancel={() => setPickerFor(null)}
                    />
                  )}
                </>
              )}
            </RankedItem>
          );
        })}
      </ul>
    </ReorderList>
  );
}
