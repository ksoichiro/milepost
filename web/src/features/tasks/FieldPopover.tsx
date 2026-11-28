import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import { useEffect, useMemo, useRef, type KeyboardEvent, type ReactNode } from "react";
import type { Milestone, Status, Task, TaskType } from "../../api/types";
import { Listbox, type ListboxItem } from "../../components/Listbox";
import { useViewport } from "../../lib/useViewport";
import styles from "./FieldPopover.module.css";

export type PopoverField = "priority" | "status" | "type" | "milestone";

export type PopoverLookups = {
  statuses: Pick<Status, "id" | "name" | "rank">[];
  types: Pick<TaskType, "id" | "name" | "rank">[];
  milestones: Pick<Milestone, "id" | "name" | "rank">[];
};

// What the popover reads from a task. A bulk edit passes one of the checked
// tasks under the ID "bulk", which only starts the option list on its value.
export type PopoverTask = Pick<
  Task,
  "id" | "priority" | "status_name" | "type_name" | "milestone_name"
>;

type Props = {
  field: PopoverField;
  task: PopoverTask;
  lookups: PopoverLookups;
  open: boolean;
  onOpenChange(open: boolean): void;
  // null clears the field (priority or milestone only).
  onPick(value: string | null): void;
  // The chip the popover hangs off; it must take a ref.
  children: ReactNode;
};

const priorities = ["P0", "P1", "P2", "P3"];

function byRank(a: { rank: string }, b: { rank: string }): number {
  return a.rank < b.rank ? -1 : a.rank > b.rank ? 1 : 0;
}

function itemsFor(field: PopoverField, lookups: PopoverLookups): ListboxItem[] {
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

function currentValue(field: PopoverField, task: PopoverTask): string | null {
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

  function onExtraKey(event: KeyboardEvent<HTMLDivElement>): boolean {
    if (field !== "priority") return false;
    const { key } = event;
    if (/^[0-3]$/.test(key)) onPick(`P${key}`);
    else if (key === "Backspace") onPick(null);
    else return false;
    return true;
  }

  return (
    <Listbox
      items={items}
      current={currentValue(field, task)}
      idPrefix={`${task.id}-${field}`}
      label={labels[field]}
      onPick={onPick}
      onExtraKey={onExtraKey}
    />
  );
}
