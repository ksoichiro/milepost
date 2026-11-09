import * as Dialog from "@radix-ui/react-dialog";
import { Link } from "@tanstack/react-router";
import { ArrowDown, ArrowUp, GripVertical, Pencil, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { useDeleteMilestone, useMoveMilestone, useUpdateMilestone } from "../../api/mutations";
import type { components } from "../../api/schema";
import { useReorderRow } from "../../components/dnd/reorder";
import { useAutosave } from "../../lib/useAutosave";
import styles from "./MilestoneRow.module.css";

type Milestone = components["schemas"]["MilestoneSummary"];

type Props = {
  prefix: string;
  milestone: Milestone;
  // Neighbors among the open milestones, which are the only ones reordered.
  previousId?: string;
  nextId?: string;
  reorderable: boolean;
  startEditing: boolean;
  onEditEnd(): void;
};

export function MilestoneRow({
  prefix,
  milestone,
  previousId,
  nextId,
  reorderable,
  startEditing,
  onEditEnd,
}: Props) {
  const update = useUpdateMilestone(prefix);
  // Autosave reports its own failures (see useAutosave).
  const autosave = useUpdateMilestone(prefix, { quiet: true });
  const move = useMoveMilestone(prefix);
  const remove = useDeleteMilestone(prefix);
  const [confirming, setConfirming] = useState(false);
  const { rowRef, handleRef, handleProps, dragging, dropSide } = useReorderRow(milestone.id);
  const [editing, setEditing] = useState(startEditing);
  // The date being edited; null when the field shows the server's value.
  const [dateDraft, setDateDraft] = useState<string | null>(null);
  // The row may render before the create response sets the focus target, so
  // entering edit mode follows the prop instead of only its first value.
  const [wasStarting, setWasStarting] = useState(startEditing);
  if (wasStarting !== startEditing) {
    setWasStarting(startEditing);
    if (startEditing) setEditing(true);
  }
  const completed = milestone.completed_at !== null;
  const total = milestone.open_task_count + milestone.done_task_count;
  const percent = total === 0 ? 0 : Math.round((milestone.done_task_count / total) * 100);

  function patch(fields: components["schemas"]["UpdateMilestoneInput"]) {
    return autosave.mutateAsync({ id: milestone.id, patch: fields }).then(() => undefined);
  }

  function commitDate(value: string) {
    if (value === (milestone.target_date ?? "")) return;
    update.mutate({
      id: milestone.id,
      patch: value === "" ? { clear_target_date: true } : { target_date: value },
    });
  }

  function finishDate() {
    if (dateDraft === null) return;
    commitDate(dateDraft);
    setDateDraft(null);
  }

  return (
    <li
      ref={rowRef}
      className={styles.row}
      data-completed={completed}
      data-dragging={dragging || undefined}
      data-drop-side={dropSide ?? undefined}
    >
      <span ref={handleRef} className={styles.handle} aria-hidden="true" {...handleProps}>
        <GripVertical size={16} aria-hidden="true" />
      </span>
      <div className={styles.main}>
        <div className={styles.title}>
          {editing ? (
            <NameEditor
              name={milestone.name}
              save={(name) => patch({ name })}
              onDone={() => {
                setEditing(false);
                onEditEnd();
              }}
            />
          ) : (
            <>
              <Link
                className={styles.name}
                to="/p/$prefix"
                params={{ prefix }}
                // The filter language takes quoted values, so names with
                // spaces or colons survive.
                search={{ q: `milestone:"${milestone.name}"` }}
              >
                {milestone.name}
              </Link>
              <button
                type="button"
                className={styles.icon}
                aria-label="Rename"
                onClick={() => setEditing(true)}
              >
                <Pencil size={14} aria-hidden="true" />
              </button>
            </>
          )}
        </div>
        <DescriptionEditor
          value={milestone.description}
          save={(description) => patch({ description })}
        />
      </div>
      <input
        className={styles.date}
        type="date"
        aria-label="Target date"
        value={dateDraft ?? milestone.target_date ?? ""}
        onChange={(changed) => {
          // Typing a year digit by digit emits a complete date at each step
          // and a half-edited field reports "", so nothing is saved until
          // blur or Enter.
          setDateDraft(changed.target.value);
        }}
        onBlur={finishDate}
        onKeyDown={(pressed) => {
          if (pressed.key === "Enter") finishDate();
        }}
      />
      <div className={styles.progress}>
        <span className={styles.counts}>
          {milestone.open_task_count} / {total}
        </span>
        <div
          className={styles.track}
          role="progressbar"
          aria-label="Done tasks"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={percent}
        >
          <div className={styles.fill} style={{ width: `${percent}%` }} />
        </div>
      </div>
      <div className={styles.actions}>
        {reorderable && (
          <>
            <button
              type="button"
              className={styles.icon}
              aria-label="Move up"
              disabled={previousId === undefined}
              onClick={() => {
                if (previousId !== undefined) {
                  move.mutate({ id: milestone.id, move: { before: previousId } });
                }
              }}
            >
              <ArrowUp size={14} aria-hidden="true" />
            </button>
            <button
              type="button"
              className={styles.icon}
              aria-label="Move down"
              disabled={nextId === undefined}
              onClick={() => {
                if (nextId !== undefined) {
                  move.mutate({ id: milestone.id, move: { after: nextId } });
                }
              }}
            >
              <ArrowDown size={14} aria-hidden="true" />
            </button>
          </>
        )}
        <button
          type="button"
          className={styles.text}
          onClick={() => update.mutate({ id: milestone.id, patch: { completed: !completed } })}
        >
          {completed ? "Reopen" : "Complete"}
        </button>
        <button
          type="button"
          className={styles.icon}
          aria-label="Delete"
          onClick={() => setConfirming(true)}
        >
          <Trash2 size={14} aria-hidden="true" />
        </button>
      </div>
      <Dialog.Root open={confirming} onOpenChange={setConfirming}>
        <Dialog.Portal>
          <Dialog.Overlay className={styles.overlay} />
          <Dialog.Content className={styles.dialog} role="alertdialog">
            <Dialog.Title className={styles.dialogTitle}>Delete milestone</Dialog.Title>
            <Dialog.Description className={styles.dialogText}>
              {milestone.name} is removed from its tasks. The tasks are kept.
            </Dialog.Description>
            <div className={styles.dialogActions}>
              <Dialog.Close className={styles.button} type="button">
                Cancel
              </Dialog.Close>
              <button
                type="button"
                className={styles.danger}
                disabled={remove.isPending}
                onClick={() =>
                  remove.mutate(milestone.id, { onSuccess: () => setConfirming(false) })
                }
              >
                Delete milestone
              </button>
            </div>
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    </li>
  );
}

// Mounted only while editing, so closing it unmounts the autosave hook, which
// sends whatever is still pending.
function NameEditor({
  name,
  save,
  onDone,
}: {
  name: string;
  save(name: string): Promise<void>;
  onDone(): void;
}) {
  const [draft, setDraft] = useState(name);
  const ref = useRef<HTMLInputElement>(null);
  const trimmed = draft.trim();
  // An empty name is not valid, so it is never sent.
  useAutosave(trimmed, save, { enabled: trimmed !== "", baseline: name });

  useEffect(() => {
    ref.current?.focus();
    ref.current?.select();
  }, []);

  return (
    <input
      ref={ref}
      className={styles.nameInput}
      aria-label="Name"
      value={draft}
      onChange={(changed) => setDraft(changed.target.value)}
      onBlur={onDone}
      onKeyDown={(pressed) => {
        // A key the drag guard already handled is not handled again.
        if (pressed.defaultPrevented) return;
        if (pressed.key === "Enter" || pressed.key === "Escape") onDone();
      }}
    />
  );
}

function DescriptionEditor({ value, save }: { value: string; save(value: string): Promise<void> }) {
  const [draft, setDraft] = useState(value);
  const { status } = useAutosave(draft, save, { baseline: value });

  // Follow the server (another tab, an agent) only while nothing of ours is
  // pending, so typing is never overwritten. Adjusting state during render
  // avoids a flash of the stale text that an effect would cause.
  const [seen, setSeen] = useState(value);
  if (seen !== value) {
    setSeen(value);
    if (status === "idle" || status === "saved") setDraft(value);
  }

  return (
    <input
      className={styles.description}
      aria-label="Description"
      placeholder="Description"
      value={draft}
      onChange={(changed) => setDraft(changed.target.value)}
    />
  );
}
