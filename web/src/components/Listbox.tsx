import { useState, type KeyboardEvent } from "react";
import styles from "./Listbox.module.css";

export type ListboxItem = {
  // null is a real choice (clear the field), not a missing one.
  value: string | null;
  label: string;
  // A short key hint shown as a keycap, such as a shortcut.
  hint?: string;
  // A line under the label that says what choosing this does.
  description?: string;
  disabled?: boolean;
};

type Props = {
  items: ListboxItem[];
  current: string | null;
  // Prefix of the option ids, unique on the page.
  idPrefix: string;
  label: string;
  onPick(value: string | null): void;
  // Runs first. Returning true means the key was handled.
  onExtraKey?(event: KeyboardEvent<HTMLDivElement>): boolean;
};

// The option list shared by Select and the task chips. Mounted only while the
// popup is open, so each opening starts fresh on the current value.
export function Listbox({ items, current, idPrefix, label, onPick, onExtraKey }: Props) {
  const [active, setActive] = useState(() =>
    Math.max(
      items.findIndex((item) => item.value === current),
      0,
    ),
  );

  function step(from: number, delta: 1 | -1): number {
    for (let i = from + delta; i >= 0 && i < items.length; i += delta) {
      if (!items[i]?.disabled) return i;
    }
    return from;
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const { key } = event;
    let handled = true;
    if (onExtraKey?.(event)) {
      // The owner took the key.
    } else if (key === "ArrowDown") setActive((i) => step(i, 1));
    else if (key === "ArrowUp") setActive((i) => step(i, -1));
    else if (key === "Home") setActive(step(-1, 1));
    else if (key === "End") setActive(step(items.length, -1));
    else if (key === "Enter") {
      const item = items[active];
      if (item && !item.disabled) onPick(item.value);
    } else if (key.length === 1 && key.trim() !== "") {
      // Repeating a letter cycles through the items that start with it.
      const letter = key.toLowerCase();
      const ordered = [...items.slice(active + 1), ...items.slice(0, active + 1)];
      const hit = ordered.find(
        (item) => !item.disabled && item.label.toLowerCase().startsWith(letter),
      );
      if (hit) setActive(items.indexOf(hit));
    } else handled = false;
    if (handled) {
      // Handled here, so the list underneath must not act on it as well.
      event.preventDefault();
      event.stopPropagation();
    }
  }

  return (
    <div
      role="listbox"
      tabIndex={-1}
      aria-label={label}
      aria-activedescendant={`${idPrefix}-${active}`}
      className={styles.list}
      onKeyDown={onKeyDown}
    >
      {items.map((item, index) => (
        <div
          key={item.value ?? "none"}
          id={`${idPrefix}-${index}`}
          role="option"
          data-value={item.value ?? ""}
          aria-selected={item.value === current}
          aria-disabled={item.disabled || undefined}
          data-active={index === active || undefined}
          className={styles.item}
          onMouseMove={() => !item.disabled && setActive(index)}
          onClick={() => !item.disabled && onPick(item.value)}
        >
          <span className={styles.text}>
            <span className={styles.label}>{item.label}</span>
            {item.description !== undefined && (
              <span className={styles.description}>{item.description}</span>
            )}
          </span>
          {item.hint !== undefined && <kbd className={styles.hint}>{item.hint}</kbd>}
        </div>
      ))}
    </div>
  );
}
