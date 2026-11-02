import { useState, type FormEvent } from "react";
import { useCreateType, useDeleteType, useMoveType, useUpdateType } from "../../api/mutations";
import type { TaskType } from "../../api/types";
import { RankedList } from "./RankedList";
import styles from "./SettingsScreen.module.css";

export function TypesSection({ prefix, types }: { prefix: string; types: TaskType[] }) {
  const create = useCreateType(prefix);
  const update = useUpdateType(prefix);
  // Autosave reports its own failures (see useAutosave).
  const rename = useUpdateType(prefix, { quiet: true });
  const remove = useDeleteType(prefix);
  const move = useMoveType(prefix);
  const [name, setName] = useState("");

  async function add(event: FormEvent) {
    event.preventDefault();
    try {
      await create.mutateAsync({ name: name.trim() });
      setName("");
    } catch {
      // Reported by the mutation.
    }
  }

  return (
    <section className={styles.section} aria-labelledby="types-heading">
      <h2 id="types-heading" className={styles.sectionHeading}>
        Task types
      </h2>
      <span className={styles.hint}>
        Renames save by themselves after you stop typing. Setting the default, reordering and
        deleting apply at once. A new type is added with the button.
      </span>
      <RankedList
        label="Task types"
        items={types}
        onRename={(id, next) => rename.mutateAsync({ id, patch: { name: next } }).then(() => {})}
        onSetDefault={(id) => update.mutate({ id, patch: { is_default: true } })}
        onMove={(id, to) => move.mutate({ id, move: to })}
        onDelete={(id, replaceWith) => remove.mutateAsync({ id, replaceWith })}
        deleteBlocked={(item) => (item.is_default ? "The default type cannot be deleted" : null)}
      />
      <form className={styles.addForm} onSubmit={(event) => void add(event)}>
        <input
          className={styles.input}
          aria-label="Type name"
          placeholder="New type"
          value={name}
          onChange={(changed) => setName(changed.target.value)}
        />
        <button
          type="submit"
          className={styles.button}
          disabled={name.trim() === "" || create.isPending}
        >
          Add type
        </button>
      </form>
    </section>
  );
}
