import { X } from "lucide-react";
import { useSyncExternalStore } from "react";
import styles from "./Toast.module.css";

type ToastItem = {
  id: number;
  kind: "error" | "info" | "warning";
  message: string;
  retry?: () => void;
  action?: { label: string; onClick: () => void };
};

const infoDurationMs = 3000;
// Long enough to read the message and reach the button.
const infoActionDurationMs = 10000;

// A module-level store so that mutation callbacks, which run outside any
// component, can raise a toast without a context.
let items: readonly ToastItem[] = [];
let nextId = 1;
const listeners = new Set<() => void>();

function setItems(next: readonly ToastItem[]): void {
  items = next;
  for (const listener of listeners) listener();
}

function dismiss(id: number): void {
  if (items.some((item) => item.id === id)) {
    setItems(items.filter((item) => item.id !== id));
  }
}

// The same message replaces the earlier toast instead of stacking: repeated
// failures of one kind say nothing new, and an older Retry would replay
// older input.
function push(item: Omit<ToastItem, "id">): number {
  const id = nextId++;
  setItems([
    ...items.filter((other) => other.kind !== item.kind || other.message !== item.message),
    { ...item, id },
  ]);
  return id;
}

export const toast = {
  // Errors stay until the user reacts: a failed write is something they
  // need to see, not something that should vanish while they look away.
  error(
    message: string,
    opts: { retry?: () => void; action?: { label: string; onClick: () => void } } = {},
  ): number {
    return push({
      kind: "error",
      message,
      ...(opts.retry && { retry: opts.retry }),
      ...(opts.action && { action: opts.action }),
    });
  },
  // A sticky info toast stays like an error: for news the user may only
  // look at after finishing something else, such as a background run.
  info(
    message: string,
    opts: { action?: { label: string; onClick: () => void }; sticky?: boolean } = {},
  ): number {
    const id = push({ kind: "info", message, ...(opts.action && { action: opts.action }) });
    if (!opts.sticky) {
      setTimeout(() => dismiss(id), opts.action ? infoActionDurationMs : infoDurationMs);
    }
    return id;
  },
  // Like an error it stays, but the work itself succeeded: something is left
  // for the user to tidy up.
  warning(message: string, opts: { action?: { label: string; onClick: () => void } } = {}): number {
    return push({ kind: "warning", message, ...(opts.action && { action: opts.action }) });
  },
  dismiss,
  // Tests only: a toast outlives the component that raised it.
  clear(): void {
    setItems([]);
  },
};

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

function getItems(): readonly ToastItem[] {
  return items;
}

export function ToastHost() {
  const current = useSyncExternalStore(subscribe, getItems);
  if (current.length === 0) return null;
  return (
    <ol className={styles.host} aria-label="Notifications">
      {current.map((item) => (
        <li
          key={item.id}
          className={item.kind === "info" ? styles.toast : `${styles.toast} ${styles[item.kind]}`}
          role={item.kind === "error" ? "alert" : "status"}
        >
          <span className={styles.message}>{item.message}</span>
          {item.retry && (
            <button
              type="button"
              className={styles.action}
              onClick={() => {
                dismiss(item.id);
                item.retry?.();
              }}
            >
              Retry
            </button>
          )}
          {item.action && (
            <button
              type="button"
              className={styles.action}
              onClick={() => {
                dismiss(item.id);
                item.action?.onClick();
              }}
            >
              {item.action.label}
            </button>
          )}
          <button
            type="button"
            className={styles.close}
            aria-label="Dismiss"
            onClick={() => dismiss(item.id)}
          >
            <X size={14} aria-hidden />
          </button>
        </li>
      ))}
    </ol>
  );
}
