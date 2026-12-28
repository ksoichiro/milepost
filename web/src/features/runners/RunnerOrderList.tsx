import { ArrowDown, ArrowUp, GripVertical, X } from "lucide-react";
import type { ReactNode } from "react";
import type { MoveInput } from "../../api/types";
import { ReorderList } from "../../components/dnd/ReorderList";
import { useReorderRow } from "../../components/dnd/reorder";
import styles from "../settings/SettingsScreen.module.css";
import own from "./RunnerOrderList.module.css";
import { runnerLabel } from "./runnerText";

// useReorderRow is per row, so the row and its handle live in one component.
function Row({ id, children }: { id: string; children(handle: ReactNode): ReactNode }) {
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

// The names after one was moved before or after another.
function moved(names: string[], name: string, move: MoveInput): string[] {
  const rest = names.filter((other) => other !== name);
  const at = rest.indexOf(move.before ?? move.after ?? "");
  if (at < 0) return names;
  rest.splice(move.before != null ? at : at + 1, 0, name);
  return rest;
}

// Runners in the order they are tried. The caller saves the new order and
// draws what belongs to a runner.
export function RunnerOrderList({
  label,
  names,
  disabled = false,
  onChange,
  children,
}: {
  label: string;
  names: string[];
  disabled?: boolean;
  onChange(names: string[]): void;
  children?(name: string): ReactNode;
}) {
  const move = (name: string, input: MoveInput) => {
    if (!disabled) onChange(moved(names, name, input));
  };
  return (
    <ReorderList ids={names} onMove={move}>
      <ol className={styles.list} aria-label={label}>
        {names.map((name, index) => {
          const previous = names[index - 1];
          const next = names[index + 1];
          const shown = runnerLabel(name);
          return (
            <Row key={name} id={name}>
              {(handle) => (
                <>
                  <div className={styles.itemRow}>
                    {handle}
                    <span className={own.name}>{shown}</span>
                    <button
                      type="button"
                      className={styles.icon}
                      aria-label={`Move ${shown} up`}
                      disabled={disabled || previous === undefined}
                      onClick={() => previous && move(name, { before: previous })}
                    >
                      <ArrowUp size={14} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className={styles.icon}
                      aria-label={`Move ${shown} down`}
                      disabled={disabled || next === undefined}
                      onClick={() => next && move(name, { after: next })}
                    >
                      <ArrowDown size={14} aria-hidden="true" />
                    </button>
                    <button
                      type="button"
                      className={styles.icon}
                      aria-label={`Remove ${shown}`}
                      title="Remove"
                      disabled={disabled}
                      onClick={() => onChange(names.filter((other) => other !== name))}
                    >
                      <X size={14} aria-hidden="true" />
                    </button>
                  </div>
                  {children?.(name)}
                </>
              )}
            </Row>
          );
        })}
      </ol>
    </ReorderList>
  );
}
