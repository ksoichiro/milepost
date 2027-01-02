import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import { useEffect, useState, type KeyboardEvent, type ReactNode } from "react";
import { DialogContent } from "../../components/DialogContent";
import type { Label, Task } from "../../api/types";
import { useViewport } from "../../lib/useViewport";
import listStyles from "../../components/Listbox.module.css";
import { LabelSwatch } from "../labels/LabelChip";
import labelStyles from "../task-detail/LabelPicker.module.css";
import { FieldPopover, type PopoverField, type PopoverLookups } from "./FieldPopover";
import fieldStyles from "./FieldPopover.module.css";
import styles from "./BulkBar.module.css";

export type BulkField = PopoverField | "labels";
export type LabelMode = "add" | "remove";

type Props = {
  // The checked tasks, at least two.
  tasks: Task[];
  lookups: PopoverLookups;
  labels: Label[];
  open: BulkField | null;
  onOpenChange(field: BulkField | null): void;
  onPick(field: PopoverField, value: string | null): void;
  onLabel(mode: LabelMode, name: string): void;
  onStartAgents(): void;
  onClear(): void;
};

const fields: { field: PopoverField; label: string }[] = [
  { field: "priority", label: "Priority" },
  { field: "status", label: "Status" },
  { field: "type", label: "Type" },
  { field: "milestone", label: "Milestone" },
];

// The bar over the list while rows are ticked: what the p / s / t / m / l keys
// open for the whole set is also reachable here, which is the only way on a
// touch screen.
export function BulkBar({
  tasks,
  lookups,
  labels,
  open,
  onOpenChange,
  onPick,
  onLabel,
  onStartAgents,
  onClear,
}: Props) {
  // The option list starts on the first task's value; picking it again changes
  // nothing, so Enter right after opening is harmless.
  const first = tasks[0];
  return (
    <div className={styles.bar} role="toolbar" aria-label="Bulk edit">
      <span className={styles.count}>{tasks.length} selected</span>
      {first &&
        fields.map(({ field, label }) => (
          <FieldPopover
            key={field}
            field={field}
            task={{ ...first, id: "bulk" }}
            lookups={lookups}
            open={open === field}
            onOpenChange={(next) => onOpenChange(next ? field : null)}
            onPick={(value) => onPick(field, value)}
          >
            <button
              type="button"
              className={styles.button}
              aria-haspopup="listbox"
              aria-expanded={open === field}
              onClick={() => onOpenChange(open === field ? null : field)}
            >
              {label}
            </button>
          </FieldPopover>
        ))}
      <LabelMenu
        labels={labels}
        open={open === "labels"}
        onOpenChange={(next) => onOpenChange(next ? "labels" : null)}
        onLabel={onLabel}
      >
        <button
          type="button"
          className={styles.button}
          aria-haspopup="listbox"
          aria-expanded={open === "labels"}
          onClick={() => onOpenChange(open === "labels" ? null : "labels")}
        >
          Labels
        </button>
      </LabelMenu>
      <button type="button" className={styles.button} onClick={onStartAgents}>
        Start agents
      </button>
      <button type="button" className={`${styles.button} ${styles.clear}`} onClick={onClear}>
        Clear selection
      </button>
    </div>
  );
}

function Chrome({
  open,
  onOpenChange,
  title,
  children,
  trigger,
}: {
  open: boolean;
  onOpenChange(open: boolean): void;
  title: string;
  children: ReactNode;
  trigger: ReactNode;
}) {
  const phone = useViewport() === "phone";

  // The body marker tells the list shortcuts that a popover owns the keys.
  useEffect(() => {
    if (!open) return;
    document.body.setAttribute("data-popover-open", "");
    return () => document.body.removeAttribute("data-popover-open");
  }, [open]);

  const focusFilter = (event: Event) => {
    event.preventDefault();
    (event.currentTarget as HTMLElement).querySelector<HTMLElement>("input")?.focus();
  };

  if (phone) {
    return (
      <>
        {trigger}
        <Dialog.Root open={open} onOpenChange={onOpenChange}>
          <Dialog.Portal>
            <Dialog.Overlay className={fieldStyles.overlay} />
            <DialogContent
              className={fieldStyles.sheet}
              data-sheet=""
              aria-describedby={undefined}
              onOpenAutoFocus={focusFilter}
            >
              <Dialog.Title className={fieldStyles.sheetTitle}>{title}</Dialog.Title>
              {children}
            </DialogContent>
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
          onOpenAutoFocus={focusFilter}
        >
          {children}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

// Labels differ from task to task, so the choice is "add this label to all" or
// "remove it from all", never a replacement that would drop the other labels.
function LabelMenu({
  labels,
  open,
  onOpenChange,
  onLabel,
  children,
}: Pick<Props, "labels" | "onLabel"> & {
  open: boolean;
  onOpenChange(open: boolean): void;
  children: ReactNode;
}) {
  return (
    <Chrome open={open} onOpenChange={onOpenChange} title="Labels" trigger={children}>
      <LabelBody
        labels={labels}
        onPick={(mode, name) => {
          onLabel(mode, name);
          onOpenChange(false);
        }}
      />
    </Chrome>
  );
}

// Mounted only while open, so each opening starts on Add with an empty filter.
function LabelBody({
  labels,
  onPick,
}: {
  labels: Label[];
  onPick(mode: LabelMode, name: string): void;
}) {
  const [mode, setMode] = useState<LabelMode>("add");
  const [text, setText] = useState("");
  const [active, setActive] = useState(0);
  const shown = labels.filter((label) =>
    label.name.toLowerCase().includes(text.trim().toLowerCase()),
  );
  const activeRow = Math.min(active, Math.max(shown.length - 1, 0));

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const { key } = event;
    if (key === "ArrowDown") setActive(Math.min(activeRow + 1, shown.length - 1));
    else if (key === "ArrowUp") setActive(Math.max(activeRow - 1, 0));
    else if (key === "Enter") {
      // An IME confirming a conversion also sends Enter.
      if (event.nativeEvent.isComposing) return;
      const row = shown[activeRow];
      if (row) onPick(mode, row.name);
    } else return;
    event.preventDefault();
    event.stopPropagation();
  }

  return (
    <>
      <div className={styles.modes} role="group" aria-label="Label action">
        {(["add", "remove"] as const).map((value) => (
          <button
            key={value}
            type="button"
            className={styles.mode}
            aria-pressed={mode === value}
            onClick={() => setMode(value)}
          >
            {value === "add" ? "Add to all" : "Remove from all"}
          </button>
        ))}
      </div>
      <input
        className={labelStyles.filter}
        role="combobox"
        aria-label="Filter labels"
        aria-expanded="true"
        aria-controls="bulk-labels"
        aria-activedescendant={shown.length > 0 ? `bulk-labels-${activeRow}` : undefined}
        placeholder="Filter"
        value={text}
        onChange={(event) => {
          setText(event.target.value);
          setActive(0);
        }}
        onKeyDown={onKeyDown}
      />
      <div id="bulk-labels" role="listbox" aria-label="Labels" className={listStyles.list}>
        {shown.length === 0 && <div className={labelStyles.empty}>No labels</div>}
        {shown.map((label, index) => (
          <div
            key={label.id}
            id={`bulk-labels-${index}`}
            role="option"
            aria-selected={false}
            data-active={index === activeRow || undefined}
            className={listStyles.item}
            onMouseMove={() => setActive(index)}
            onClick={() => onPick(mode, label.name)}
          >
            <span className={labelStyles.name}>
              <LabelSwatch color={label.color} />
              {label.name}
            </span>
          </div>
        ))}
      </div>
    </>
  );
}
