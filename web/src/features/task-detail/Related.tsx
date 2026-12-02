import { useNavigate } from "@tanstack/react-router";
import { Unlink } from "lucide-react";
import { useState } from "react";
import { useLinkTasks, useStartRelationScan, useUnlinkTasks } from "../../api/mutations";
import { useRelationScan } from "../../api/queries";
import type { TaskDetail } from "../../api/types";
import { RelationSuggestions } from "./RelationSuggestions";
import { TaskSearchPicker } from "./TaskSearchPicker";
import styles from "./Section.module.css";
import { Listbox } from "../../components/Listbox";
import { PickerPopup } from "../../components/PickerPopup";
import { TaskId } from "../../components/TaskId";

type LinkKind = "related" | "blocks" | "blocked_by" | "duplicates";

const kindLabel: Record<string, string> = {
  blocks: "Blocks",
  blocked_by: "Blocked by",
  duplicates: "Duplicates",
  duplicated_by: "Duplicated by",
};

export function Related({ task }: { task: TaskDetail }) {
  const navigate = useNavigate();
  const link = useLinkTasks();
  const unlink = useUnlinkTasks();
  const { data: scan } = useRelationScan(task.display_id);
  const startScan = useStartRelationScan(task.display_id);
  // The kind being added, from this task's point of view; null when closed.
  const [adding, setAdding] = useState<LinkKind | null>(null);
  const [menuOpen, setMenuOpen] = useState(false);
  const related = task.related ?? [];

  return (
    <section className={styles.section} aria-label="Related">
      <div className={styles.bar}>
        <h3 className={styles.heading}>Related</h3>
        <div className={styles.actions}>
          <PickerPopup
            open={menuOpen}
            onOpenChange={setMenuOpen}
            trigger={
              <button type="button" className={styles.link}>
                Add
              </button>
            }
            title="Add relation"
            focusSelector="[role=listbox]"
          >
            <Listbox
              items={[
                { value: "related", label: "Related", description: "A related task" },
                {
                  value: "blocked_by",
                  label: "Prerequisite",
                  description: "A task that must finish before this one",
                },
                {
                  value: "blocks",
                  label: "Dependent",
                  description: "A task that waits for this one",
                },
                {
                  value: "duplicates",
                  label: "Original",
                  description: "The original task that this duplicates",
                },
              ]}
              current={null}
              idPrefix="relation-kind"
              label="Relation kind"
              onPick={(value) => {
                if (value !== null) {
                  setMenuOpen(false);
                  setAdding(value as LinkKind);
                }
              }}
            />
          </PickerPopup>
          <button
            type="button"
            className={styles.link}
            disabled={startScan.isPending || scan?.state === "running"}
            onClick={() => startScan.mutate()}
          >
            Find duplicates
          </button>
        </div>
      </div>
      <RelationSuggestions taskId={task.display_id} prefix={task.prefix} scan={scan} />
      {related.length > 0 && (
        <ul className={styles.list}>
          {related.map((other) => (
            <li key={other.display_id} className={styles.row}>
              <TaskId id={other.display_id} />
              {kindLabel[other.kind] !== undefined && (
                <span className={styles.id}>{kindLabel[other.kind]}</span>
              )}
              <button
                type="button"
                className={styles.item}
                onClick={() =>
                  void navigate({
                    to: "/p/$prefix/tasks/$id",
                    params: { prefix: task.prefix, id: other.display_id },
                    search: true,
                  })
                }
              >
                <span className={styles.title}>{other.title}</span>
              </button>
              <button
                type="button"
                className={styles.icon}
                aria-label={`Unlink ${other.display_id}`}
                title={`Unlink ${other.display_id}`}
                onClick={() =>
                  unlink.mutate({ id: task.display_id, other: other.display_id, kind: other.kind })
                }
              >
                <Unlink size={14} aria-hidden />
              </button>
            </li>
          ))}
        </ul>
      )}
      {adding !== null && (
        <TaskSearchPicker
          exclude={task.display_id}
          onClose={() => setAdding(null)}
          onPick={(other) => {
            link.mutate({
              id: task.display_id,
              other,
              ...(adding !== "related" && { kind: adding }),
            });
            setAdding(null);
          }}
        />
      )}
    </section>
  );
}
