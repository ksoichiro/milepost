import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useRef, useState } from "react";
import { errorMessage, useCheckUpdates, useRequestUpdate } from "../../api/mutations";
import { updaterFinal, useUpdater, useUpdaterLog } from "../../api/queries";
import dialogStyles from "../agent/StartDialog.module.css";
import styles from "./PreferencesScreen.module.css";
import panel from "./UpdaterSection.module.css";

const stateLabels: Record<string, string> = {
  testing: "Running the migration test",
  building: "Building",
  backing_up: "Backing up the database",
  swapping: "Replacing the binary",
  verifying: "Waiting for the new server",
  rolling_back: "Rolling back",
};

const workLabels: Record<string, string> = {
  agent_session: "Agent session",
  agent_job: "Finish or merge job",
  refine: "Refine run",
  relation_scan: "Relation scan",
  refine_analysis: "Refine analysis",
  inbox_sort: "Inbox sort",
};

// The agent polls every 2 seconds, so a request older than this means it is
// not running.
function waitedLong(requestedAt: string): boolean {
  return Date.now() - new Date(requestedAt).getTime() > 20_000;
}

function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

// The log box has one size whether or not there is a log, and follows the end
// of the log while it grows.
function LogBox({ name, live }: { name: string | null; live: boolean }) {
  const log = useUpdaterLog(name, live);
  const ref = useRef<HTMLPreElement>(null);
  const text = (log.data?.text ?? "").trimEnd().split("\n").slice(-200).join("\n");
  useEffect(() => {
    const el = ref.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [text]);
  return (
    <pre
      ref={ref}
      className={`${panel.log}${text === "" ? ` ${panel.logEmpty}` : ""}`}
      aria-label="Update log"
      tabIndex={0}
    >
      {text === "" ? "No update log yet." : text}
    </pre>
  );
}

// "Server update": starts the updater agent (fuda updater run), which builds a
// commit of main and swaps the binary. Hidden when the server has no
// [updater] repo_path.
export function UpdaterSection() {
  const updater = useUpdater();
  const request = useRequestUpdate();
  const check = useCheckUpdates();
  const [confirming, setConfirming] = useState(false);
  const info = updater.data;
  if (info === undefined || !info.configured) return null;

  const { status, main } = info;
  const work = info.running_work ?? [];
  const requested = info.requested;
  const stateRunning = !updaterFinal(status.state);
  // A request the updater agent has not picked up yet is also "in progress".
  const running = stateRunning || requested !== undefined;
  // A failed fetch while an update runs is the restart, not an error.
  const reconnecting = updater.isError && running;
  // `git describe` ends in an abbreviation of the commit, so the running
  // version contains the first 7 characters of main's SHA when it is current.
  const upToDate = main !== undefined && info.version.includes(shortSha(main.sha));
  const latestLog = (info.logs ?? [])[0] ?? null;
  const failedState = !running && (status.state === "failed" || status.state === "rolled_back");
  let statusText = "";
  if (reconnecting) statusText = "Reconnecting…";
  else if (stateRunning) {
    statusText = `${stateLabels[status.state] ?? status.state}${status.sha ? ` (${shortSha(status.sha)})` : ""}`;
  } else if (requested !== undefined) {
    statusText = `Update requested, waiting for the updater (${shortSha(requested.sha)})`;
  } else if (status.state === "succeeded") statusText = `Updated to ${status.to_version}.`;
  else if (failedState) {
    statusText = `${status.state === "rolled_back" ? "Rolled back: " : "Failed: "}${status.message}`;
  } else statusText = "No update running.";

  return (
    <section id="update" className={styles.group} aria-labelledby="pref-update-heading">
      <h2 id="pref-update-heading" className={styles.groupHeading}>
        Server update
      </h2>
      <span className={styles.hint}>
        Builds a commit of main and replaces the running server. It rolls back by itself if the new
        server does not start.
      </span>
      <div className={styles.field}>
        <span>Running</span>
        <span data-testid="update-running-version">{info.version}</span>
      </div>
      {main !== undefined && (
        <div className={styles.field}>
          <span>Latest on main</span>
          <span data-testid="update-main">
            {shortSha(main.sha)} {main.subject}
          </span>
        </div>
      )}
      <div>
        <button
          type="button"
          className={styles.saveButton}
          disabled={running || check.isPending}
          onClick={() => check.mutate()}
        >
          {check.isPending ? "Checking…" : "Check for updates"}
        </button>{" "}
        <button
          type="button"
          className={styles.saveButton}
          disabled={running || main === undefined || upToDate}
          onClick={() => setConfirming(true)}
        >
          Update
        </button>
      </div>
      <div className={panel.panel}>
        <div
          className={panel.statusRow}
          role={failedState ? "alert" : "status"}
          aria-busy={running}
        >
          <span className={panel.spinnerSlot} aria-hidden="true">
            {running && <span className={panel.spinner} data-testid="update-spinner" />}
          </span>
          <span className={failedState ? styles.error : undefined}>{statusText}</span>
        </div>
        <LogBox name={latestLog} live={running} />
        <div className={panel.notes} aria-live="polite">
          {check.isError ? (
            <span role="alert" className={styles.error}>
              {errorMessage(check.error)}
            </span>
          ) : !stateRunning && requested !== undefined && waitedLong(requested.requested_at) ? (
            <span className={styles.hint}>
              The updater has not picked it up yet. Check that its launchd agent is running
              (launchctl print gui/$(id -u)/com.ksoichiro.fuda-updater).
            </span>
          ) : check.isSuccess && !running ? (
            <span data-testid="update-check-result">
              {check.data.advanced
                ? `main moved to ${shortSha(check.data.sha)}.`
                : check.data.message}
            </span>
          ) : null}
        </div>
      </div>
      {confirming && main !== undefined && (
        <Dialog.Root
          open
          onOpenChange={(open) => !open && !request.isPending && setConfirming(false)}
        >
          <Dialog.Portal>
            <Dialog.Overlay className={dialogStyles.overlay} />
            <Dialog.Content className={dialogStyles.dialog} aria-describedby={undefined}>
              <Dialog.Title className={dialogStyles.title}>Update the server?</Dialog.Title>
              <div className={dialogStyles.form}>
                <p>
                  Build <code>{shortSha(main.sha)}</code> {main.subject} and restart the server.
                  Open pages reconnect by themselves.
                </p>
                {work.length > 0 && (
                  <div>
                    <p className={dialogStyles.error}>The restart interrupts this work:</p>
                    <ul aria-label="Running work">
                      {work.map((w, i) => (
                        <li key={`${w.kind}-${w.task_id}-${i}`}>
                          {workLabels[w.kind] ?? w.kind}
                          {w.task_id !== "" ? ` ${w.task_id}` : ""}: {w.detail}
                        </li>
                      ))}
                    </ul>
                  </div>
                )}
                {request.isError && (
                  <p role="alert" className={dialogStyles.error}>
                    {errorMessage(request.error)}
                  </p>
                )}
                <div className={dialogStyles.actions}>
                  <Dialog.Close
                    className={dialogStyles.secondary}
                    type="button"
                    disabled={request.isPending}
                  >
                    Cancel
                  </Dialog.Close>
                  <button
                    type="button"
                    className={dialogStyles.primary}
                    disabled={request.isPending}
                    onClick={() =>
                      request.mutate(main.sha, { onSuccess: () => setConfirming(false) })
                    }
                  >
                    {work.length > 0 ? "Update anyway" : "Update"}
                  </button>
                </div>
              </div>
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
      )}
    </section>
  );
}
