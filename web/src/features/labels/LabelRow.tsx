import * as Dialog from "@radix-ui/react-dialog";
import { Link } from "@tanstack/react-router";
import { Palette, Pencil, Trash2 } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { DialogContent } from "../../components/DialogContent";
import { useDeleteLabel, useUpdateLabel } from "../../api/mutations";
import type { Label, UpdateLabelInput } from "../../api/types";
import { useAutosave } from "../../lib/useAutosave";
import { labelTerm } from "./filter";
import { LabelSwatch } from "./LabelChip";
import styles from "./LabelRow.module.css";

// Enough hues to tell labels apart at a glance. Any other color goes in the
// hex field.
const labelPalette = [
  "#d73a4a",
  "#e99695",
  "#fbca04",
  "#0e8a16",
  "#006b75",
  "#1d76db",
  "#5319e7",
  "#b60205",
  "#6e7781",
];

const hexColor = /^#[0-9a-fA-F]{6}$/;

type Props = {
  prefix: string;
  label: Label;
};

export function LabelRow({ prefix, label }: Props) {
  // Autosave reports its own failures (see useAutosave).
  const autosave = useUpdateLabel(prefix, { quiet: true });
  const update = useUpdateLabel(prefix);
  const remove = useDeleteLabel(prefix);
  const [renaming, setRenaming] = useState(false);
  const [coloring, setColoring] = useState(false);
  const [confirming, setConfirming] = useState(false);

  function patch(fields: UpdateLabelInput) {
    return autosave.mutateAsync({ id: label.id, patch: fields }).then(() => undefined);
  }

  return (
    <li className={styles.row}>
      <div className={styles.line}>
        <button
          type="button"
          className={styles.swatchButton}
          aria-label="Color"
          aria-expanded={coloring}
          onClick={() => setColoring(!coloring)}
        >
          <LabelSwatch color={label.color} />
          <Palette size={12} aria-hidden="true" />
        </button>
        <div className={styles.main}>
          <div className={styles.title}>
            {renaming ? (
              <NameEditor
                name={label.name}
                save={(name) => patch({ name })}
                onDone={() => setRenaming(false)}
              />
            ) : (
              <>
                <Link
                  className={styles.name}
                  to="/p/$prefix"
                  params={{ prefix }}
                  // The filter language takes quoted values, so names with
                  // spaces or colons survive.
                  search={{ q: labelTerm(label.name) }}
                >
                  {label.name}
                </Link>
                <button
                  type="button"
                  className={styles.icon}
                  aria-label="Rename"
                  onClick={() => setRenaming(true)}
                >
                  <Pencil size={14} aria-hidden="true" />
                </button>
              </>
            )}
          </div>
          <DescriptionEditor
            value={label.description}
            save={(description) => patch({ description })}
          />
        </div>
        <span className={styles.counts}>
          {label.open_task_count} open · {label.done_task_count} done
        </span>
        <button
          type="button"
          className={styles.icon}
          aria-label="Delete"
          onClick={() => setConfirming(true)}
        >
          <Trash2 size={14} aria-hidden="true" />
        </button>
      </div>
      {coloring && (
        <ColorEditor
          color={label.color}
          save={(color) => update.mutate({ id: label.id, patch: { color } })}
        />
      )}
      <Dialog.Root open={confirming} onOpenChange={setConfirming}>
        <Dialog.Portal>
          <Dialog.Overlay className={styles.overlay} />
          <DialogContent className={styles.dialog} role="alertdialog">
            <Dialog.Title className={styles.dialogTitle}>Delete label</Dialog.Title>
            <Dialog.Description className={styles.dialogText}>
              {label.name} is removed from its tasks. The tasks are kept.
            </Dialog.Description>
            <div className={styles.dialogActions}>
              <Dialog.Close className={styles.button} type="button">
                Cancel
              </Dialog.Close>
              <button
                type="button"
                className={styles.danger}
                disabled={remove.isPending}
                onClick={() => remove.mutate(label.id, { onSuccess: () => setConfirming(false) })}
              >
                Delete label
              </button>
            </div>
          </DialogContent>
        </Dialog.Portal>
      </Dialog.Root>
    </li>
  );
}

function ColorEditor({ color, save }: { color: string; save(color: string): void }) {
  // The text being typed; null when the field shows the server's value.
  const [draft, setDraft] = useState<string | null>(null);
  const text = draft ?? color;
  // Empty means the default color, anything else must be a full #rrggbb.
  const valid = text === "" || hexColor.test(text);

  function commit() {
    if (draft === null) return;
    if (valid && text !== color) save(text.toLowerCase());
    if (valid) setDraft(null);
  }

  return (
    <div className={styles.colors}>
      <button
        type="button"
        className={styles.paletteButton}
        aria-label="Default color"
        aria-pressed={color === ""}
        onClick={() => save("")}
      >
        <LabelSwatch color="" />
      </button>
      {labelPalette.map((value) => (
        <button
          key={value}
          type="button"
          className={styles.paletteButton}
          aria-label={`Color ${value}`}
          aria-pressed={color.toLowerCase() === value}
          onClick={() => save(value)}
        >
          <LabelSwatch color={value} />
        </button>
      ))}
      <input
        className={styles.hex}
        aria-label="Hex color"
        aria-invalid={!valid}
        placeholder="#rrggbb"
        value={text}
        onChange={(changed) => setDraft(changed.target.value.trim())}
        onBlur={commit}
        onKeyDown={(pressed) => {
          if (pressed.key === "Enter") commit();
        }}
      />
    </div>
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
        if (pressed.key === "Enter" || pressed.key === "Escape") onDone();
      }}
    />
  );
}

function DescriptionEditor({ value, save }: { value: string; save(value: string): Promise<void> }) {
  const [draft, setDraft] = useState(value);
  const { status } = useAutosave(draft, save, { baseline: value });

  // Follow the server (another tab, an agent) only while nothing of ours is
  // pending, so typing is never overwritten.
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
