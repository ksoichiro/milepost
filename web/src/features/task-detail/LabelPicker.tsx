import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import { Check, Tag } from "lucide-react";
import { useEffect, useState, type KeyboardEvent } from "react";
import { useCreateLabel } from "../../api/mutations";
import type { Label, TaskDetail, UpdateTaskInput } from "../../api/types";
import { useOnline } from "../../lib/online";
import { useViewport } from "../../lib/useViewport";
import fieldStyles from "../tasks/FieldPopover.module.css";
import { LabelSwatch } from "../labels/LabelChip";
import styles from "./LabelPicker.module.css";

type Props = {
  task: TaskDetail;
  labels: Label[];
  open: boolean;
  onOpenChange(open: boolean): void;
  onPatch(patch: UpdateTaskInput): void;
};

function sameName(a: string, b: string): boolean {
  return a.toLowerCase() === b.toLowerCase();
}

// The trigger button and the picker it opens: an anchored popover, or a bottom
// sheet on a phone like the other field popovers.
export function LabelPicker({ task, labels, open, onOpenChange, onPatch }: Props) {
  const online = useOnline();
  const phone = useViewport() === "phone";
  const current = (task.labels ?? []).map((label) => label.name);

  // The body marker tells the list shortcuts that a popover owns the keys.
  useEffect(() => {
    if (!open) return;
    document.body.setAttribute("data-popover-open", "");
    return () => document.body.removeAttribute("data-popover-open");
  }, [open]);

  const trigger = (
    <button
      type="button"
      className={styles.trigger}
      aria-label={`Labels: ${current.length === 0 ? "none" : current.join(", ")}`}
      disabled={!online}
      title={online ? undefined : "offline"}
      onClick={() => onOpenChange(true)}
    >
      <Tag size={12} aria-hidden="true" />
      Labels
    </button>
  );

  const body = <Body task={task} labels={labels} onPatch={onPatch} />;

  if (phone) {
    return (
      <>
        {trigger}
        <Dialog.Root open={open} onOpenChange={onOpenChange}>
          <Dialog.Portal>
            <Dialog.Overlay className={fieldStyles.overlay} />
            <Dialog.Content
              className={fieldStyles.sheet}
              data-sheet=""
              aria-describedby={undefined}
              onOpenAutoFocus={(event) => {
                event.preventDefault();
                (event.currentTarget as HTMLElement).querySelector<HTMLElement>("input")?.focus();
              }}
            >
              <Dialog.Title className={fieldStyles.sheetTitle}>Labels</Dialog.Title>
              {body}
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
      </>
    );
  }

  return (
    <Popover.Root open={open} onOpenChange={onOpenChange}>
      <Popover.Anchor asChild>{trigger}</Popover.Anchor>
      <Popover.Portal>
        <Popover.Content
          className={fieldStyles.content}
          align="start"
          sideOffset={4}
          onOpenAutoFocus={(event) => {
            event.preventDefault();
            (event.currentTarget as HTMLElement).querySelector<HTMLElement>("input")?.focus();
          }}
        >
          {body}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

type Row = { kind: "label"; label: Label } | { kind: "create"; name: string };

// Mounted only while the picker is open, so each opening starts with an empty
// filter on the first label.
function Body({ task, labels, onPatch }: Pick<Props, "task" | "labels" | "onPatch">) {
  const create = useCreateLabel(task.prefix);
  const [text, setText] = useState("");
  const [active, setActive] = useState(0);
  const current = (task.labels ?? []).map((label) => label.name);

  const needle = text.trim();
  const shown = labels.filter((label) => label.name.toLowerCase().includes(needle.toLowerCase()));
  const exact = labels.some((label) => sameName(label.name, needle));
  const rows: Row[] = shown.map((label) => ({ kind: "label", label }));
  if (needle !== "" && !exact) rows.push({ kind: "create", name: needle });
  const activeRow = Math.min(active, Math.max(rows.length - 1, 0));

  function toggle(label: Label) {
    const has = current.some((name) => sameName(name, label.name));
    onPatch({
      labels: has
        ? current.filter((name) => !sameName(name, label.name))
        : [...current, label.name],
    });
  }

  async function createAndAttach(name: string) {
    try {
      const created = await create.mutateAsync({ name });
      onPatch({ labels: [...current, created.name] });
      setText("");
      setActive(0);
    } catch {
      // The mutation already reported it; the text stays so it can be fixed.
    }
  }

  function pick(row: Row | undefined) {
    if (row === undefined) return;
    if (row.kind === "label") toggle(row.label);
    else void createAndAttach(row.name);
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const { key } = event;
    if (key === "ArrowDown") setActive(Math.min(activeRow + 1, rows.length - 1));
    else if (key === "ArrowUp") setActive(Math.max(activeRow - 1, 0));
    else if (key === "Enter") {
      // An IME confirming a conversion also sends Enter.
      if (event.nativeEvent.isComposing) return;
      pick(rows[activeRow]);
    } else return;
    // Handled here, so the list underneath must not act on it as well.
    event.preventDefault();
    event.stopPropagation();
  }

  return (
    <>
      <input
        className={styles.filter}
        role="combobox"
        aria-label="Filter or create a label"
        aria-expanded="true"
        aria-controls={`${task.id}-labels`}
        aria-activedescendant={rows.length > 0 ? `${task.id}-labels-${activeRow}` : undefined}
        placeholder="Filter or create"
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          setActive(0);
        }}
        onKeyDown={onKeyDown}
      />
      <div
        id={`${task.id}-labels`}
        role="listbox"
        aria-label="Labels"
        aria-multiselectable="true"
        className={fieldStyles.list}
      >
        {rows.length === 0 && <div className={styles.empty}>No labels yet</div>}
        {rows.map((row, index) => {
          const selected =
            row.kind === "label" && current.some((name) => sameName(name, row.label.name));
          return (
            <div
              key={row.kind === "label" ? row.label.id : "create"}
              id={`${task.id}-labels-${index}`}
              role="option"
              aria-selected={selected}
              data-active={index === activeRow || undefined}
              className={fieldStyles.item}
              onMouseMove={() => setActive(index)}
              onClick={() => pick(row)}
            >
              {row.kind === "label" ? (
                <>
                  <span className={styles.name}>
                    <LabelSwatch color={row.label.color} />
                    {row.label.name}
                  </span>
                  <span className={styles.check}>
                    {selected && <Check size={14} aria-hidden="true" />}
                  </span>
                </>
              ) : (
                <span className={styles.create}>Create {row.name}</span>
              )}
            </div>
          );
        })}
      </div>
    </>
  );
}
