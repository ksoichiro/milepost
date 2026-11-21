import { useState, type FormEvent } from "react";
import { fetchScheme } from "../../lib/base16";
import { getPreferences, setPreferences, usePreferences } from "../../lib/preferences";
import styles from "./PreferencesScreen.module.css";
import { SchemeBrowser } from "./SchemeBrowser";

type ImportState =
  { kind: "idle" } | { kind: "loading" } | { kind: "error"; message: string; url: string };

// Imports a base16 scheme from a URL into the preferences and selects it.
// Only the converted colors are kept, so the palette needs no network later.
export function PaletteImport() {
  const { importedPalettes } = usePreferences();
  const [url, setUrl] = useState("");
  const [state, setState] = useState<ImportState>({ kind: "idle" });

  async function importFrom(target: string) {
    setState({ kind: "loading" });
    try {
      const entry = await fetchScheme(target);
      // Read again: the list may have changed while the request ran.
      const current = getPreferences().importedPalettes;
      const next = current.some((existing) => existing.id === entry.id)
        ? current.map((existing) => (existing.id === entry.id ? entry : existing))
        : [...current, entry];
      setPreferences({ importedPalettes: next, palette: entry.id });
      setUrl("");
      setState({ kind: "idle" });
    } catch (error) {
      setState({
        kind: "error",
        message: error instanceof Error ? error.message : "Could not import this palette.",
        url: target,
      });
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    void importFrom(url);
  }

  function remove(id: string) {
    const { importedPalettes: current, palette } = getPreferences();
    setPreferences({
      importedPalettes: current.filter((entry) => entry.id !== id),
      palette: palette === id ? "default" : palette,
    });
  }

  return (
    <form className={styles.field} onSubmit={submit}>
      <SchemeBrowser busy={state.kind === "loading"} onPick={(picked) => void importFrom(picked)} />
      <label htmlFor="pref-palette-url">base16 scheme URL</label>
      <div className={styles.saveRow}>
        <input
          id="pref-palette-url"
          className={`${styles.input} ${styles.grow}`}
          placeholder="https://github.com/tinted-theming/schemes/blob/spec-0.11/base16/..."
          value={url}
          onChange={(changed) => setUrl(changed.target.value)}
        />
        <button
          type="submit"
          className={styles.button}
          disabled={state.kind === "loading" || url.trim() === ""}
        >
          Import
        </button>
      </div>
      {state.kind === "loading" && <span className={styles.hint}>Importing…</span>}
      {state.kind === "error" && (
        <span className={styles.error} role="alert">
          {state.message}{" "}
          <button
            type="button"
            className={styles.button}
            onClick={() => void importFrom(state.url)}
          >
            Retry
          </button>
        </span>
      )}
      <span className={styles.hint}>
        A base16 or base24 scheme in YAML, for example from tinted-theming/schemes on GitHub. The
        server has to allow cross-origin requests. The colors are kept in this browser.
      </span>
      {importedPalettes.length > 0 && (
        // Folded so that many imports do not stretch the screen.
        <details className={styles.importedSection}>
          <summary>Imported palettes ({importedPalettes.length})</summary>
          <ul className={styles.importedList} aria-label="Imported palettes">
            {importedPalettes.map((entry) => (
              <li key={entry.id} className={`${styles.saveRow} ${styles.importedRow}`}>
                <span className={styles.grow} title={entry.url}>
                  {entry.label} <span className={styles.hint}>({entry.mode})</span>
                </span>
                <button
                  type="button"
                  className={`${styles.button} ${styles.danger}`}
                  aria-label={`Remove ${entry.label}`}
                  onClick={() => remove(entry.id)}
                >
                  Remove
                </button>
              </li>
            ))}
          </ul>
        </details>
      )}
    </form>
  );
}
