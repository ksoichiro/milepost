import { useState } from "react";
import { useOnline } from "../../lib/online";
import type { Label, TaskDetail, UpdateTaskInput } from "../../api/types";
import { FieldPopover, type PopoverField, type PopoverLookups } from "../tasks/FieldPopover";
import { LabelChip } from "../labels/LabelChip";
import { StatusDot } from "../tasks/TaskRow";
import { LabelPicker } from "./LabelPicker";
import { ParentPicker } from "./ParentPicker";
import styles from "./TaskSelectors.module.css";

type Props = {
  task: TaskDetail;
  lookups: PopoverLookups;
  // The project's labels, for the picker.
  labels: Label[];
  // The picker's state lives in the detail so that the "l" key can open it.
  labelsOpen: boolean;
  onLabelsOpenChange(open: boolean): void;
  onPatch(patch: UpdateTaskInput): void;
};

const fields: { field: PopoverField; label: string }[] = [
  { field: "status", label: "Status" },
  { field: "priority", label: "Priority" },
  { field: "type", label: "Type" },
  { field: "milestone", label: "Milestone" },
];

function valueOf(task: TaskDetail, field: PopoverField): string | null {
  return {
    status: task.status_name,
    priority: task.priority,
    type: task.type_name,
    milestone: task.milestone_name,
  }[field];
}

// Same patch shapes as the list's popovers: a value sets, null clears.
function patchFor(field: PopoverField, value: string | null): UpdateTaskInput {
  if (field === "priority") return value === null ? { clear_priority: true } : { priority: value };
  if (field === "milestone") {
    return value === null ? { clear_milestone: true } : { milestone: value };
  }
  return value === null ? {} : { [field]: value };
}

export function TaskSelectors({
  task,
  lookups,
  labels,
  labelsOpen,
  onLabelsOpenChange,
  onPatch,
}: Props) {
  const [open, setOpen] = useState<PopoverField | null>(null);
  const online = useOnline();
  return (
    <div className={styles.selectors}>
      {fields.map(({ field, label }) => {
        const value = valueOf(task, field);
        return (
          <FieldPopover
            key={field}
            field={field}
            task={task}
            lookups={lookups}
            open={open === field}
            onOpenChange={(next) => setOpen(next ? field : null)}
            onPick={(picked) => {
              if (picked !== value) onPatch(patchFor(field, picked));
            }}
          >
            <button
              type="button"
              className={styles.chip}
              aria-label={`${label}: ${value ?? "none"}`}
              disabled={!online}
              title={online ? undefined : "offline"}
              onClick={() => setOpen(field)}
            >
              {field === "status" && (
                <StatusDot name={task.status_name} category={task.status_category} />
              )}
              {value ?? label}
            </button>
          </FieldPopover>
        );
      })}
      {(task.labels ?? []).map((label) => (
        <LabelChip key={label.id} prefix={task.prefix} label={label} size="large" />
      ))}
      <LabelPicker
        task={task}
        labels={labels}
        open={labelsOpen}
        onOpenChange={onLabelsOpenChange}
        onPatch={onPatch}
      />
      <ParentPicker task={task} onPatch={onPatch} />
    </div>
  );
}
