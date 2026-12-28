import * as Dialog from "@radix-ui/react-dialog";
import { useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { CloudUpload, RotateCw, Send, TriangleAlert } from "lucide-react";
import type { ReactNode } from "react";
import { api, expectData } from "../api/client";
import { errorMessage } from "../api/mutations.tasks";
import { queryKeys } from "../api/queries";
import { toast } from "../components/Toast";
import { describeEntry, discardEntry, entryText, overwriteWithMine, retryEntry } from "./actions";
import { diffRows } from "./diff";
import { useQueueEntries } from "./queue";
import { flushQueue } from "./replay";
import type { Entry, UpdateEntry } from "./types";
import { useQueuePanel } from "./useQueuePanel";
import styles from "./QueueBadge.module.css";
import { ButtonIcon } from "../components/ButtonIcon";

// Run an action of the panel; a failure is shown, never swallowed.
async function attempt(action: () => Promise<unknown>): Promise<void> {
  try {
    await action();
  } catch (error) {
    toast.error(errorMessage(error));
  }
}

function confirmDiscard(entry: Entry): boolean {
  const text = entryText(entry);
  const lost = text === undefined ? "" : `\n\nThis text will be lost:\n${text}`;
  return window.confirm(`Discard "${describeEntry(entry)}"? It was never sent.${lost}`);
}

function Conflict({ entry }: { entry: UpdateEntry }) {
  const qc = useQueryClient();
  const server = useQuery({
    queryKey: queryKeys.offlineConflict(entry.taskId, entry.seq),
    queryFn: async () =>
      expectData(await api.GET("/api/v1/tasks/{id}", { params: { path: { id: entry.taskId } } })),
    // The server's version as it is now, not a cached one.
    gcTime: 0,
    staleTime: 0,
  });
  if (server.isPending) return <p className={styles.note}>Loading the server's version…</p>;
  if (server.isError) {
    return <p className={styles.note}>Could not load the server's version. Try again later.</p>;
  }
  const rows = diffRows(entry.patch, server.data);
  return (
    <>
      <p className={styles.note}>{entry.taskId} changed on the server after you edited it.</p>
      <table className={styles.diff}>
        <thead>
          <tr>
            <th scope="col">Field</th>
            <th scope="col">Yours</th>
            <th scope="col">Server</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.field}>
              <th scope="row">{row.field}</th>
              <td>{row.mine}</td>
              <td>{row.server}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.primary}
          onClick={() => void attempt(() => overwriteWithMine(qc, entry, server.data.updated_at))}
        >
          Use mine
        </button>
        <button
          type="button"
          className={styles.button}
          onClick={() => void attempt(() => discardEntry(qc, entry))}
        >
          Use the server's
        </button>
      </div>
    </>
  );
}

function Item({ entry, qc }: { entry: Entry; qc: QueryClient }) {
  return (
    <li className={styles.item} data-state={entry.state}>
      <div className={styles.line}>
        <span className={styles.what}>{describeEntry(entry)}</span>
        <span className={styles.tag}>
          {entry.state === "pending"
            ? "Waiting"
            : entry.state === "conflict"
              ? "Conflict"
              : "Failed"}
        </span>
      </div>
      {entry.state === "conflict" && entry.kind === "update" && <Conflict entry={entry} />}
      {entry.state === "failed" && (
        <>
          <p className={styles.note}>{entry.error ?? "The server refused this change."}</p>
          <div className={styles.actions}>
            <button
              type="button"
              className={styles.primary}
              onClick={() => void attempt(() => retryEntry(qc, entry))}
            >
              <ButtonIcon icon={RotateCw} />
              Retry
            </button>
            <button
              type="button"
              className={styles.button}
              onClick={() => {
                if (confirmDiscard(entry)) void attempt(() => discardEntry(qc, entry));
              }}
            >
              Discard
            </button>
          </div>
        </>
      )}
      {entry.state === "pending" && (
        <div className={styles.actions}>
          <button
            type="button"
            className={styles.button}
            onClick={() => {
              if (confirmDiscard(entry)) void attempt(() => discardEntry(qc, entry));
            }}
          >
            Discard
          </button>
        </div>
      )}
    </li>
  );
}

// The panel that lists the queue. The children may hold a Dialog.Trigger; an
// opener outside takes the focus back in onCloseAutoFocus.
export function QueuePanel({
  open,
  onOpenChange,
  onCloseAutoFocus,
  children,
}: {
  open: boolean;
  onOpenChange(open: boolean): void;
  onCloseAutoFocus?(event: Event): void;
  children?: ReactNode;
}) {
  const entries = useQueueEntries();
  const qc = useQueryClient();
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      {children}
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <Dialog.Content className={styles.dialog} onCloseAutoFocus={onCloseAutoFocus}>
          <Dialog.Title className={styles.title}>Queued changes</Dialog.Title>
          <Dialog.Description className={styles.description}>
            Changes made without a connection are kept on this device and sent in order when the
            server answers.
          </Dialog.Description>
          <ul className={styles.list}>
            {entries.map((entry) => (
              <Item key={entry.seq} entry={entry} qc={qc} />
            ))}
          </ul>
          <div className={styles.footer}>
            <button
              type="button"
              className={styles.button}
              onClick={() => void attempt(() => flushQueue(qc))}
            >
              <ButtonIcon icon={Send} />
              Send now
            </button>
            <Dialog.Close className={styles.button}>Close</Dialog.Close>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// The top bar's view of the offline queue: how many writes wait, whether any
// needs the owner, and the way to the panel.
export function QueueBadge({ compact = false }: { compact?: boolean }) {
  const entries = useQueueEntries();
  const [open, setOpen] = useQueuePanel();
  if (entries.length === 0) return null;
  const attention = entries.filter((entry) => entry.state !== "pending").length;
  const label =
    attention > 0
      ? `${attention} need${attention === 1 ? "s" : ""} attention`
      : `${entries.length} queued`;
  return (
    <QueuePanel open={open} onOpenChange={setOpen}>
      <Dialog.Trigger asChild>
        <button
          type="button"
          className={styles.badge}
          data-attention={attention > 0 ? "" : undefined}
          aria-label={`Queued changes: ${label}`}
          title={`Queued changes: ${label}`}
        >
          {compact && attention > 0 ? (
            <TriangleAlert size={14} aria-hidden />
          ) : (
            <CloudUpload size={14} aria-hidden />
          )}
          {compact ? attention || entries.length : label}
        </button>
      </Dialog.Trigger>
    </QueuePanel>
  );
}
