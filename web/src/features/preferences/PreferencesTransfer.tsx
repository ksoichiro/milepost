import { useRef, useState } from "react";
import { getPreferences } from "../../lib/preferences";
import {
  exportPreferences,
  importPreferences,
  preferencesFileName,
} from "../../lib/preferencesFile";
import type { Quiet } from "../../lib/push";
import styles from "./PreferencesScreen.module.css";

type Result = { kind: "imported"; name: string } | { kind: "error"; message: string };

function download() {
  const url = URL.createObjectURL(new Blob([exportPreferences()], { type: "application/json" }));
  const link = document.createElement("a");
  link.href = url;
  link.download = preferencesFileName(new Date());
  link.click();
  // The browser reads the blob after the click returns, so it must outlive it.
  setTimeout(() => URL.revokeObjectURL(url), 60_000);
}

// Saves the settings of this browser to a file and replaces them from one, so
// that they survive a reinstall of the PWA.
export function PreferencesTransfer({
  pushOn,
  onImported,
}: {
  pushOn: boolean;
  onImported: (quiet: Quiet) => void;
}) {
  const fileInput = useRef<HTMLInputElement>(null);
  const [result, setResult] = useState<Result | null>(null);

  async function importFrom(file: File) {
    let text: string;
    try {
      text = await file.text();
    } catch {
      setResult({ kind: "error", message: "This file could not be read as JSON." });
      return;
    }
    try {
      importPreferences(text);
    } catch (error) {
      setResult({
        kind: "error",
        message: error instanceof Error ? error.message : "Could not import this file.",
      });
      return;
    }
    const { pushQuietStart, pushQuietEnd } = getPreferences();
    onImported({ start: pushQuietStart, end: pushQuietEnd });
    setResult({ kind: "imported", name: file.name });
  }

  return (
    <div className={styles.field} role="group" aria-labelledby="pref-transfer-label">
      <span id="pref-transfer-label">Export and import</span>
      <div className={styles.buttonRow}>
        <button type="button" className={styles.button} onClick={download}>
          Export settings
        </button>
        {/* No accept: a phone can report a downloaded .json under another type
            and would refuse it. A wrong file is caught when it is read. */}
        <input
          ref={fileInput}
          type="file"
          hidden
          aria-label="Settings file"
          onChange={(changed) => {
            const file = changed.target.files?.[0];
            if (file !== undefined) void importFrom(file);
            // The same file can be picked again.
            changed.target.value = "";
          }}
        />
        <button type="button" className={styles.button} onClick={() => fileInput.current?.click()}>
          Import settings
        </button>
      </div>
      {result?.kind === "error" && (
        <span className={styles.error} role="alert">
          {result.message} Nothing was changed.
        </span>
      )}
      {result?.kind === "imported" && (
        <span role="status">
          Settings imported from {result.name}.
          {!pushOn &&
            " Notifications are off in this browser. Turn them on below if you want them."}
        </span>
      )}
      <span className={styles.hint}>
        Saves the settings of this browser to a file, for example before you reinstall the app.
        Importing replaces the current ones. The access token is not in the file.
      </span>
    </div>
  );
}
