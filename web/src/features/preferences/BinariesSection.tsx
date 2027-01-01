import { Link } from "@tanstack/react-router";
import { useDetectBinaries } from "../../api/mutations";
import { useBinaries } from "../../api/queries";
import styles from "./PreferencesScreen.module.css";

const labels: Record<string, string> = { claude: "Claude Code", codex: "Codex" };

export function BinariesSection() {
  const binaries = useBinaries();
  const detect = useDetectBinaries();

  return (
    <section id="binaries" className={styles.group} aria-labelledby="pref-binaries-heading">
      <h2 id="pref-binaries-heading" className={styles.groupHeading}>
        Claude Code and Codex
      </h2>
      <span className={styles.hint}>
        The programs found on this server&apos;s own machine, used for the Refine runs and agent
        sessions that run here. Work on another runner uses the programs on that machine: see{" "}
        <Link to="/preferences" hash="runners">
          Runners
        </Link>{" "}
        for what each one has. They are detected when the server starts. Detect again after
        installing or moving one on this server: new Refine runs and agent sessions here then use
        what is found.
      </span>
      {binaries.isError && (
        <span className={styles.error} role="alert">
          {binaries.error.message}
        </span>
      )}
      {binaries.data?.binaries?.map((b) => (
        <div
          key={b.name}
          role="group"
          aria-label={labels[b.name] ?? b.name}
          className={`${styles.field} ${styles.binary}`}
        >
          <strong>{labels[b.name] ?? b.name}</strong>
          <span>{b.available ? "Found" : "Not found"}</span>
          {b.path !== undefined && <code>{b.path}</code>}
          {b.version !== undefined && <span className={styles.hint}>{b.version}</span>}
          {b.version_error !== undefined && (
            <span className={styles.hint}>Version unknown: {b.version_error}</span>
          )}
          {b.reason !== undefined && <span className={styles.hint}>{b.reason}</span>}
        </div>
      ))}
      <div>
        <button
          type="button"
          className={styles.button}
          disabled={detect.isPending}
          onClick={() => detect.mutate()}
        >
          {detect.isPending ? "Detecting…" : "Detect again"}
        </button>
      </div>
      {detect.error && (
        <span className={styles.error} role="alert">
          {detect.error.message}
        </span>
      )}
    </section>
  );
}
