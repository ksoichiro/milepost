import { useEffect, useState, type KeyboardEvent } from "react";
import type { Base16Colors } from "../../lib/base16";
import {
  filterSchemes,
  loadSchemeCatalog,
  loadSchemeColors,
  type CatalogScheme,
} from "../../lib/schemeCatalog";
import { useNearViewport } from "../agent/useNearViewport";
import styles from "./PreferencesScreen.module.css";

type ListState =
  | { kind: "loading" }
  | { kind: "error"; message: string }
  | { kind: "ready"; list: CatalogScheme[] };

// Background first, then the text and the accents most of the UI uses.
const swatchKeys = ["base00", "base05", "base08", "base0A", "base0B", "base0D", "base0E"] as const;

// Reads the entry's file only once it scrolls into the list's view, so
// opening the list fetches a screenful, not every scheme.
function Swatch({ url }: { url: string }) {
  const [ref, near] = useNearViewport<HTMLSpanElement>();
  const [colors, setColors] = useState<Base16Colors | null>(null);
  useEffect(() => {
    if (!near) return;
    let live = true;
    loadSchemeColors(url).then(
      (loaded) => {
        if (live) setColors(loaded);
      },
      // No swatch for a file that fails; picking it still shows the error.
      () => {},
    );
    return () => {
      live = false;
    };
  }, [near, url]);
  return (
    <span ref={ref} className={styles.swatch} aria-hidden="true" data-swatch>
      {colors && swatchKeys.map((key) => <span key={key} style={{ background: colors[key] }} />)}
    </span>
  );
}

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

  function keyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key !== "Enter") return;
    // The field sits next to the URL form; Enter must not submit that.
    event.preventDefault();
    const first = matches[0];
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
            {matches.map((scheme) => (
              <li key={scheme.url}>
                <button
                  type="button"
                  className={styles.schemeItem}
                  disabled={busy}
                  title={scheme.url}
                  onClick={() => onPick(scheme.url)}
                >
                  <Swatch url={scheme.url} />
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
              : `${matches.length} ${matches.length === 1 ? "scheme" : "schemes"}.`}{" "}
            Picking one imports and selects it.
          </span>
        </>
      )}
    </div>
  );
}
