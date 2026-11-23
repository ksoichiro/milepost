import { useState, type FormEvent } from "react";
import {
  useCreateStatus,
  useDeleteStatus,
  useMoveStatus,
  useUpdateStatus,
} from "../../api/mutations";
import type { Status, StatusCategory } from "../../api/types";
import { RankedList } from "./RankedList";
import { Select } from "../../components/Select";
import styles from "./SettingsScreen.module.css";

const categories: StatusCategory[] = [
  "backlog",
  "todo",
  "in_progress",
  "waiting",
  "done",
  "canceled",
];

// What a category means for a task, shown under each choice.
const categoryHints: Record<StatusCategory, string> = {
  backlog: "Unfinished work that is not ready to start",
  todo: "Ready to start, and a candidate for agent auto start",
  in_progress: "Work that is under way",
  waiting: "Open work that waits for someone outside to act",
  done: "Finished work, sets the completion time",
  canceled: "Discarded work, sets the completion time",
};

function categoryLabel(category: StatusCategory): string {
  return category.replace("_", " ");
}

export function StatusesSection({ prefix, statuses }: { prefix: string; statuses: Status[] }) {
  const create = useCreateStatus(prefix);
  const update = useUpdateStatus(prefix);
  // Autosave reports its own failures (see useAutosave).
  const rename = useUpdateStatus(prefix, { quiet: true });
  const remove = useDeleteStatus(prefix);
  const move = useMoveStatus(prefix);
  const [name, setName] = useState("");
  const [category, setCategory] = useState<StatusCategory>("todo");

  async function add(event: FormEvent) {
    event.preventDefault();
    try {
      await create.mutateAsync({ name: name.trim(), category });
      setName("");
    } catch {
      // Reported by the mutation.
    }
  }

  return (
    <section className={styles.section} aria-labelledby="statuses-heading">
      <h2 id="statuses-heading" className={styles.sectionHeading}>
        Statuses
      </h2>
      <span className={styles.hint}>
        Renames save by themselves after you stop typing. Setting the default, reordering and
        deleting apply at once. A new status is added with the button.
      </span>
      <RankedList
        label="Statuses"
        items={statuses}
        onRename={(id, next) => rename.mutateAsync({ id, patch: { name: next } }).then(() => {})}
        onSetDefault={(id) => update.mutate({ id, patch: { is_default: true } })}
        onMove={(id, to) => move.mutate({ id, move: to })}
        onDelete={(id, replaceWith) => remove.mutateAsync({ id, replaceWith })}
        deleteBlocked={(item) => {
          if (item.is_default) return "The default status cannot be deleted";
          const finished = item.category === "done" || item.category === "canceled";
          const peers = statuses.filter((other) => other.category === item.category);
          return finished && peers.length === 1
            ? "At least one done/canceled status is required"
            : null;
        }}
        renderExtra={(item) => (
          <span className={styles.category}>{categoryLabel(item.category)}</span>
        )}
      />
      <form className={styles.addForm} onSubmit={(event) => void add(event)}>
        <input
          className={styles.input}
          aria-label="Status name"
          placeholder="New status"
          value={name}
          onChange={(changed) => setName(changed.target.value)}
        />
        <Select
          aria-label="Status category"
          value={category}
          onChange={(next) => setCategory(next as StatusCategory)}
          options={categories.map((option) => ({
            value: option,
            label: categoryLabel(option),
            description: categoryHints[option],
          }))}
        />
        <button
          type="submit"
          className={styles.button}
          disabled={name.trim() === "" || create.isPending}
        >
          Add status
        </button>
      </form>
    </section>
  );
}
