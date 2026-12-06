import { LoaderCircle, Sparkles, X } from "lucide-react";
import { useEffect, useState, type FormEvent } from "react";
import { useCreateSavedFilter, useStartAISearch } from "../../api/mutations";
import { useAISearch } from "../../api/queries";
import type { AISearch } from "../../api/types";
import styles from "./AISearchRow.module.css";

type Props = {
  prefix: string;
  // The search on screen (the URL's ai), or none while a condition is typed.
  searchId: string | undefined;
  onStarted(id: string): void;
  // Puts the AI's filter in the filter box, once per search.
  onApplyQuery(q: string): void;
  onClose(): void;
};

// The queries put in the filter box already, by search ID. Module-level so a
// remount (the detail opening on a phone) does not apply a query again over
// what the owner typed since.
const applied = new Set<string>();

// The AI search row under the Tasks toolbar: a condition in plain words, then
// the search's progress and result. The run goes on on the server when the
// row is closed.
export function AISearchRow({ prefix, searchId, onStarted, onApplyQuery, onClose }: Props) {
  const search = useAISearch(searchId).data;
  const start = useStartAISearch(prefix);
  const [text, setText] = useState("");

  useEffect(() => {
    if (search?.state !== "succeeded" || applied.has(search.id)) return;
    applied.add(search.id);
    onApplyQuery(search.query);
  }, [search, onApplyQuery]);

  function run(condition: string, savedFilterId?: string) {
    start.mutate(
      { text: condition, ...(savedFilterId !== undefined && { saved_filter_id: savedFilterId }) },
      { onSuccess: (started) => onStarted(started.id) },
    );
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (text.trim() !== "") run(text.trim());
  }

  const close = (
    <button type="button" className={styles.icon} aria-label="Close AI search" onClick={onClose}>
      <X size={16} aria-hidden />
    </button>
  );

  if (searchId === undefined || search === undefined) {
    return (
      <section className={styles.row} aria-label="AI search">
        <form className={styles.form} onSubmit={submit}>
          <Sparkles size={16} aria-hidden className={styles.mark} />
          <input
            autoFocus
            aria-label="Describe the tasks to find"
            placeholder="Describe the tasks to find"
            className={styles.input}
            value={text}
            maxLength={1000}
            disabled={searchId !== undefined}
            onChange={(event) => setText(event.target.value)}
          />
          <button
            type="submit"
            className={styles.action}
            disabled={text.trim() === "" || start.isPending || searchId !== undefined}
          >
            Search
          </button>
          {close}
        </form>
        <p className={styles.note}>Uses the Refine AI. A search can take a minute.</p>
      </section>
    );
  }

  return (
    <section className={styles.row} aria-label="AI search">
      <div className={styles.head}>
        <Sparkles size={16} aria-hidden className={styles.mark} />
        <p className={styles.text} title={search.text}>
          {search.text}
        </p>
        {close}
      </div>
      <Status
        search={search}
        onRetry={() => run(search.text, search.saved_filter_id || undefined)}
      />
    </section>
  );
}

function Status({ search, onRetry }: { search: AISearch; onRetry(): void }) {
  if (search.state === "running") {
    return (
      <p className={`${styles.note} ${styles.running}`} role="status">
        <LoaderCircle size={16} role="img" aria-label="Searching" className={styles.spinner} />
        Searching…
      </p>
    );
  }
  if (search.state === "failed") {
    return (
      <div className={styles.result}>
        <p className={styles.error} role="alert">
          {search.error || "The search failed."}
        </p>
        <button type="button" className={styles.action} onClick={onRetry}>
          Search again
        </button>
      </div>
    );
  }
  const matches = search.matches ?? [];
  return (
    <div className={styles.result}>
      {search.judged ? (
        <>
          <p className={styles.note} role="status">
            <strong className={styles.mode}>AI picked</strong>{" "}
            {matches.length === 0
              ? `No task matched among ${search.compared}.`
              : `${matches.length} of ${search.compared} tasks.`}{" "}
            Running it again can give a different result.
          </p>
          {search.remainder !== "" && (
            <p className={styles.note}>Judged by reading the tasks: {search.remainder}</p>
          )}
        </>
      ) : (
        <p className={styles.note} role="status">
          <strong className={styles.mode}>Filter</strong> The whole condition became the filter, so
          the same list comes back every time.
        </p>
      )}
      <SaveSearch search={search} />
    </div>
  );
}

function SaveSearch({ search }: { search: AISearch }) {
  const create = useCreateSavedFilter();
  const [saving, setSaving] = useState(false);
  const [name, setName] = useState("");
  if (search.saved) return <p className={styles.note}>Saved.</p>;
  if (!saving) {
    return (
      <button type="button" className={styles.action} onClick={() => setSaving(true)}>
        Save
      </button>
    );
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (name.trim() === "") return;
    create.mutate(
      {
        name,
        query: search.query,
        text: search.text,
        // A search without a filter can only be answered by the AI again.
        judge: search.judged || search.query === "",
        search_id: search.id,
      },
      { onSuccess: () => setSaving(false) },
    );
  }

  return (
    <form className={styles.form} onSubmit={submit}>
      <input
        autoFocus
        aria-label="Search name"
        placeholder="Name"
        className={styles.name}
        value={name}
        maxLength={80}
        onChange={(event) => setName(event.target.value)}
      />
      <button type="submit" className={styles.action} disabled={create.isPending}>
        Save
      </button>
      <button type="button" className={styles.action} onClick={() => setSaving(false)}>
        Cancel
      </button>
    </form>
  );
}
