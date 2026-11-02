import { Plus } from "lucide-react";
import { useState } from "react";
import { useCreateMilestone, useMoveMilestone } from "../../api/mutations";
import { useLookups } from "../../api/queries";
import { ReorderList } from "../../components/dnd/ReorderList";
import { Skeleton } from "../../components/Skeleton";
import { AskFab } from "../chat/AskFab";
import { MilestoneRow } from "./MilestoneRow";
import styles from "./MilestonesScreen.module.css";

export function MilestonesScreen({ prefix }: { prefix: string }) {
  const lookups = useLookups(prefix);
  const create = useCreateMilestone(prefix);
  const moveMilestone = useMoveMilestone(prefix);
  // The row to put into name editing once the refetch brings it in.
  const [focusId, setFocusId] = useState<string | null>(null);

  if (lookups.milestones === undefined) {
    return (
      <section className={styles.screen}>
        <h1 className={styles.heading}>Milestones</h1>
        {lookups.isPending ? <Skeleton rows={4} /> : <p role="alert">Could not load milestones.</p>}
      </section>
    );
  }

  const open = lookups.milestones.filter((milestone) => milestone.completed_at === null);
  const completed = lookups.milestones.filter((milestone) => milestone.completed_at !== null);

  return (
    <section className={styles.screen}>
      <div className={styles.header}>
        <h1 className={styles.heading}>Milestones</h1>
        <button
          type="button"
          className={styles.add}
          disabled={create.isPending}
          onClick={() =>
            create.mutate(
              { name: "New milestone" },
              { onSuccess: (created) => setFocusId(created?.id ?? null) },
            )
          }
        >
          <Plus size={14} aria-hidden="true" />
          Add milestone
        </button>
      </div>
      <ReorderList
        ids={open.map((milestone) => milestone.id)}
        onMove={(id, move) => moveMilestone.mutate({ id, move })}
      >
        <ul className={styles.list} aria-label="Open milestones">
          {open.map((milestone, index) => (
            <MilestoneRow
              key={milestone.id}
              prefix={prefix}
              milestone={milestone}
              previousId={open[index - 1]?.id}
              nextId={open[index + 1]?.id}
              reorderable
              startEditing={milestone.id === focusId}
              onEditEnd={() => setFocusId(null)}
            />
          ))}
        </ul>
      </ReorderList>
      {completed.length > 0 && (
        <details className={styles.completed}>
          <summary>Completed ({completed.length})</summary>
          <ul className={styles.list} aria-label="Completed milestones">
            {completed.map((milestone) => (
              <MilestoneRow
                key={milestone.id}
                prefix={prefix}
                milestone={milestone}
                reorderable={false}
                startEditing={false}
                onEditEnd={() => {}}
              />
            ))}
          </ul>
        </details>
      )}
      {/* No "New task" button on this page, so it takes the bottom slot. */}
      <AskFab prefix={prefix} stacked={false} />
    </section>
  );
}
