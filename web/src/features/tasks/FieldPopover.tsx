import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import type { Milestone, Status, Task, TaskType } from "../../api/types";
import { useViewport } from "../../lib/useViewport";
import styles from "./FieldPopover.module.css";

export type PopoverField = "priority" | "status" | "type" | "milestone";

export type PopoverLookups = {
  statuses: Pick<Status, "id" | "name" | "rank">[];
  types: Pick<TaskType, "id" | "name" | "rank">[];
  milestones: Pick<Milestone, "id" | "name" | "rank">[];
};

type Props = {
  field: PopoverField;
  task: Task;
  lookups: PopoverLookups;
  open: boolean;
  onOpenChange(open: boolean): void;
  // null clears the field (priority or milestone only).
  onPick(value: string | null): void;
  // The chip the popover hangs off; it must take a ref.
  children: ReactNode;
};

type Item = { value: string | null; label: string; hint?: string };

const priorities = ["P0", "P1", "P2", "P3"];

function byRank(a: { rank: string }, b: { rank: string }): number {
  return a.rank < b.rank ? -1 : a.rank > b.rank ? 1 : 0;
}

function itemsFor(field: PopoverField, lookups: PopoverLookups): Item[] {
  switch (field) {
    case "priority":
      return [
        ...priorities.map((value, index) => ({ value, label: value, hint: String(index) })),
        { value: null, label: "None", hint: "Backspace" },
      ];
    case "status":
      return [...lookups.statuses].sort(byRank).map((s) => ({ value: s.name, label: s.name }));
    case "type":
      return [...lookups.types].sort(byRank).map((t) => ({ value: t.name, label: t.name }));
    case "milestone":
      return [
        { value: null, label: "None" },
        ...[...lookups.milestones].sort(byRank).map((m) => ({ value: m.name, label: m.name })),
      ];
  }
}

function currentValue(field: PopoverField, task: Task): string | null {
  switch (field) {
    case "priority":
      return task.priority;
    case "status":
      return task.status_name;
    case "type":
      return task.type_name;
    case "milestone":
      return task.milestone_name;
  }
}

const labels: Record<PopoverField, string> = {
  priority: "Priority",
  status: "Status",
  type: "Type",
  milestone: "Milestone",
};

export function FieldPopover({
  field,
  task,
  lookups,
  open,
  onOpenChange,
  onPick,
  children,
}: Props) {
  // The body marker tells the list shortcuts that a popover owns the keys.
  useEffect(() => {
    if (!open) return;
    document.body.setAttribute("data-popover-open", "");
    return () => document.body.removeAttribute("data-popover-open");
  }, [open]);

  // The sheet has no trigger for Radix to hand focus back to, and the row it
  // otherwise falls back to is not on screen while the detail replaces the
  // list, so the element focused at opening is remembered.
  const opener = useRef<HTMLElement | null>(null);
  const phone = useViewport() === "phone";

  // An anchored popover has no room on a phone, so the same options come up as
  // a bottom sheet. The chip is rendered as is; the sheet does not need it.
  if (phone) {
    return (
      <>
        {children}
        <Dialog.Root open={open} onOpenChange={onOpenChange}>
          <Dialog.Portal>
            <Dialog.Overlay className={styles.overlay} />
            <Dialog.Content
              className={styles.sheet}
              data-sheet=""
              aria-describedby={undefined}
              onOpenAutoFocus={(event) => {
                event.preventDefault();
                // Still the opener here: focus has not moved into the sheet.
                opener.current =
                  document.activeElement instanceof HTMLElement ? document.activeElement : null;
                (event.currentTarget as HTMLElement)
                  .querySelector<HTMLElement>("[role=listbox]")
                  ?.focus();
              }}
              onCloseAutoFocus={(event) => {
                event.preventDefault();
                const row = document.querySelector<HTMLElement>(`[data-task-id="${task.id}"]`);
                (row ?? opener.current)?.focus();
                opener.current = null;
              }}
            >
              <Dialog.Title className={styles.sheetTitle}>{labels[field]}</Dialog.Title>
              <OptionList
                field={field}
                task={task}
                lookups={lookups}
                onPick={(value) => {
                  onPick(value);
                  onOpenChange(false);
                }}
              />
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
      </>
    );
  }

  return (
    <Popover.Root open={open} onOpenChange={onOpenChange}>
      <Popover.Anchor asChild>{children}</Popover.Anchor>
      <Popover.Portal>
        <Popover.Content
          className={styles.content}
          align="start"
          sideOffset={4}
          onOpenAutoFocus={(event) => {
            event.preventDefault();
            (event.currentTarget as HTMLElement)
              .querySelector<HTMLElement>("[role=listbox]")
              ?.focus();
          }}
          onCloseAutoFocus={(event) => {
            // There is no trigger to hand focus back to, so it goes to the row.
            event.preventDefault();
            document.querySelector<HTMLElement>(`[data-task-id="${task.id}"]`)?.focus();
          }}
        >
          <OptionList
            field={field}
            task={task}
            lookups={lookups}
            onPick={(value) => {
              onPick(value);
              onOpenChange(false);
            }}
          />
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

// Mounted only while the popover is open, so each opening starts fresh on the
// current value.
function OptionList({
  field,
  task,
  lookups,
  onPick,
}: Pick<Props, "field" | "task" | "lookups" | "onPick">) {
  const items = useMemo(() => itemsFor(field, lookups), [field, lookups]);
  const current = currentValue(field, task);
  const [active, setActive] = useState(() =>
    Math.max(
      items.findIndex((item) => item.value === current),
      0,
    ),
  );

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const { key } = event;
    let handled = true;
    if (key === "ArrowDown") setActive((i) => Math.min(i + 1, items.length - 1));
    else if (key === "ArrowUp") setActive((i) => Math.max(i - 1, 0));
    else if (key === "Enter") {
      const item = items[active];
      if (item) onPick(item.value);
    } else if (field === "priority" && /^[0-3]$/.test(key)) onPick(`P${key}`);
    else if (field === "priority" && key === "Backspace") onPick(null);
    else if (field !== "priority" && key.length === 1 && key.trim() !== "") {
      // Repeating a letter cycles through the items that start with it.
      const letter = key.toLowerCase();
      const ordered = [...items.slice(active + 1), ...items.slice(0, active + 1)];
      const hit = ordered.find((item) => item.label.toLowerCase().startsWith(letter));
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
      aria-label={labels[field]}
      aria-activedescendant={`${task.id}-${field}-${active}`}
      className={styles.list}
      onKeyDown={onKeyDown}
    >
      {items.map((item, index) => (
        <div
          key={item.value ?? "none"}
          id={`${task.id}-${field}-${index}`}
          role="option"
          aria-selected={item.value === current}
          data-active={index === active || undefined}
          className={styles.item}
          onMouseMove={() => setActive(index)}
          onClick={() => onPick(item.value)}
        >
          <span className={styles.label}>{item.label}</span>
          {item.hint !== undefined && <kbd className={styles.hint}>{item.hint}</kbd>}
        </div>
      ))}
    </div>
  );
}
