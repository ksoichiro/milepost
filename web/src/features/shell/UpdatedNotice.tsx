import { useState } from "react";
import { useServerVersion } from "../../api/queries";
import { newWorkerTimeoutMs, reloadOntoNewBuild } from "../../pwa";
import styles from "./AppLayout.module.css";

// Shown when the server reports a different version than the one this page
// first saw: the service worker keeps serving the old UI until it reloads. It
// never reloads by itself, so an unsaved edit is not lost.
export function UpdatedNotice() {
  const version = useServerVersion();
  const [first, setFirst] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  if (first === null && version !== null) setFirst(version);
  if (version === null || first === null || version === first) return null;
  const reload = () => {
    setLoading(true);
    const worker = "serviceWorker" in navigator ? navigator.serviceWorker : undefined;
    void reloadOntoNewBuild(window, worker, newWorkerTimeoutMs);
  };
  return (
    <div className={styles.updatedNotice} role="status">
      Updated to {version}.{" "}
      <button type="button" className={styles.button} onClick={reload} disabled={loading}>
        {loading ? "Loading the new version…" : "Reload"}
      </button>
    </div>
  );
}
