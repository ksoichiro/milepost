import { Sparkles } from "lucide-react";
import { useState, type FormEvent } from "react";
import {
  useCreateSavedFilter,
  useDeleteSavedFilter,
  useUpdateSavedFilter,
} from "../../api/mutations";
import { useSavedFilters } from "../../api/queries";
import type { SavedFilter } from "../../api/types";
import styles from "./SavedFilters.module.css";

type Props = {
  // The query now in the filter field (the URL's).
  q: string;
  onApply(q: string): void;
  // Starts a new AI search from a saved one that needs the AI's judgment.
  onAiSearch?(filter: SavedFilter): void;
  // The saved filter the AI search on screen was started from, if any.
  aiFilterId?: string;
  // An AI search result is on screen; it has its own Save.
  aiShown?: boolean;
};

// Chips that apply a saved filter in one tap, a form that saves the current
// query under a name, and an edit mode to rename or delete. The filters are
// kept on the server and shared by every project.
export function SavedFilters({ q, onApply, onAiSearch, aiFilterId, aiShown = false }: Props) {
  const filters = useSavedFilters().data ?? [];
  const [saving, setSaving] = useState(false);
  const [editing, setEditing] = useState(false);
  const query = q.trim();
  const canSave =
    !aiShown && query !== "" && !filters.some((filter) => !filter.judge && filter.query === query);

  if (filters.length === 0 && !canSave && !saving) return null;

  return (
    <div className={styles.bar}>
      <ul className={styles.chips} aria-label="Saved filters">
        {filters.map((filter) => (
          <li key={filter.id}>
            {editing ? (
              <EditRow filter={filter} />
            ) : (
              <button
                type="button"
                className={styles.chip}
                aria-pressed={
                  filter.judge
                    ? aiFilterId === filter.id
                    : filter.query !== "" && filter.query === query
                }
                title={
                  filter.judge
                    ? `Runs the AI search again, which takes a while: ${filter.text}`
                    : filter.query
                }
                onClick={() =>
                  filter.judge && onAiSearch ? onAiSearch(filter) : onApply(filter.query)
                }
              >
                {filter.text !== "" && <Sparkles size={12} aria-hidden className={styles.mark} />}
                {filter.name}
              </button>
            )}
          </li>
        ))}
      </ul>
      {saving ? (
        <SaveForm query={query} onDone={() => setSaving(false)} />
      ) : (
        <>
          {canSave && (
            <button type="button" className={styles.action} onClick={() => setSaving(true)}>
              Save filter
            </button>
          )}
          {filters.length > 0 && (
            <button
              type="button"
              className={styles.action}
              aria-pressed={editing}
              onClick={() => setEditing(!editing)}
            >
              {editing ? "Done" : "Edit"}
            </button>
          )}
        </>
      )}
    </div>
  );
}

function SaveForm({ query, onDone }: { query: string; onDone(): void }) {
  const create = useCreateSavedFilter();
  const [name, setName] = useState("");

  function submit(event: FormEvent) {
    event.preventDefault();
    if (name.trim() === "") return;
    create.mutate({ name, query }, { onSuccess: onDone });
  }

  return (
    <form className={styles.form} onSubmit={submit}>
      <input
        autoFocus
        aria-label="Filter name"
        className={styles.input}
        value={name}
        maxLength={80}
        placeholder="Name"
        onChange={(event) => setName(event.target.value)}
      />
      <button type="submit" className={styles.action} disabled={create.isPending}>
        Save
      </button>
      <button type="button" className={styles.action} onClick={onDone}>
        Cancel
      </button>
    </form>
  );
}

function EditRow({ filter }: { filter: SavedFilter }) {
  const update = useUpdateSavedFilter();
  const remove = useDeleteSavedFilter();
  const [name, setName] = useState(filter.name);
  const changed = name.trim() !== "" && name.trim() !== filter.name;

  function submit(event: FormEvent) {
    event.preventDefault();
    if (changed) update.mutate({ id: filter.id, patch: { name } });
  }

  return (
    <form className={styles.form} onSubmit={submit}>
      <input
        aria-label={`Name of ${filter.name}`}
        className={styles.input}
        value={name}
        maxLength={80}
        onChange={(event) => setName(event.target.value)}
      />
      <button type="submit" className={styles.action} disabled={!changed || update.isPending}>
        Rename
      </button>
      <button
        type="button"
        className={styles.action}
        aria-label={`Delete ${filter.name}`}
        disabled={remove.isPending}
        onClick={() => remove.mutate(filter.id)}
      >
        Delete
      </button>
    </form>
  );
}
