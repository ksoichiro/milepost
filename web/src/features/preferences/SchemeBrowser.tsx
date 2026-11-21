import { useState, type KeyboardEvent } from "react";
import { filterSchemes, loadSchemeCatalog, type CatalogScheme } from "../../lib/schemeCatalog";
import styles from "./PreferencesScreen.module.css";

type ListState =
  | { kind: "loading" }
  | { kind: "error"; message: string }
  | { kind: "ready"; list: CatalogScheme[] };

// Enough to scan without rendering all of the ~500 entries at once.
const shownMax = 50;

// The tinted-theming scheme list, filtered by name. Picking an entry hands its
// raw URL to the same import as a typed URL.
export function SchemeBrowser({ busy, onPick }: { busy: boolean; onPick: (url: string) => void }) {
  const [open, setOpen] = useState(false);
  const [state, setState] = useState<ListState>({ kind: "loading" });
  const [query, setQuery] = useState("");

  async function load() {
    setState({ kind: "loading" });
    try {
      setState({ kind: "ready", list: await loadSchemeCatalog() });
    } catch (error) {
      setState({
        kind: "error",
        message: error instanceof Error ? error.message : "Could not load the scheme list.",
      });
    }
  }

  if (!open) {
    return (
      <div>
        <button
          type="button"
          className={styles.button}
          onClick={() => {
            setOpen(true);
            void load();
          }}
        >
          Browse tinted-theming schemes
        </button>
      </div>
    );
  }

  const matches = state.kind === "ready" ? filterSchemes(state.list, query) : [];
  const shown = matches.slice(0, shownMax);

  function keyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key !== "Enter") return;
    // The field sits next to the URL form; Enter must not submit that.
    event.preventDefault();
    const first = shown[0];
    if (first && !busy) onPick(first.url);
  }

  return (
    <div className={styles.field}>
      <div className={styles.saveRow}>
        <input
          className={`${styles.input} ${styles.grow}`}
          aria-label="Search schemes"
          placeholder="Search tinted-theming schemes"
          value={query}
          onChange={(changed) => setQuery(changed.target.value)}
          onKeyDown={keyDown}
        />
        <button type="button" className={styles.button} onClick={() => setOpen(false)}>
          Hide scheme list
        </button>
      </div>
      {state.kind === "loading" && <span className={styles.hint}>Loading schemes…</span>}
      {state.kind === "error" && (
        <span className={styles.error} role="alert">
          {state.message}{" "}
          <button type="button" className={styles.button} onClick={() => void load()}>
            Retry
          </button>
        </span>
      )}
      {state.kind === "ready" && (
        <>
          <ul className={styles.schemeList} aria-label="Schemes">
            {shown.map((scheme) => (
              <li key={scheme.url}>
                <button
                  type="button"
                  className={styles.schemeItem}
                  disabled={busy}
                  title={scheme.url}
                  onClick={() => onPick(scheme.url)}
                >
                  {scheme.name}
                  {scheme.system === "base24" && (
                    <>
                      {" "}
                      <span className={styles.hint}>base24</span>
                    </>
                  )}
                </button>
              </li>
            ))}
          </ul>
          <span className={styles.hint}>
            {matches.length === 0
              ? "No scheme matches."
              : matches.length > shown.length
                ? `${matches.length - shown.length} more, narrow the search to see them.`
                : `${matches.length} ${matches.length === 1 ? "scheme" : "schemes"}.`}{" "}
            Picking one imports and selects it.
          </span>
        </>
      )}
    </div>
  );
}
