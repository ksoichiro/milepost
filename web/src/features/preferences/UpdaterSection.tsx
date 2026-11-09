import * as Dialog from "@radix-ui/react-dialog";
import { useState } from "react";
import { errorMessage, useCheckUpdates, useRequestUpdate } from "../../api/mutations";
import { updaterFinal, useUpdater, useUpdaterLog } from "../../api/queries";
import dialogStyles from "../agent/StartDialog.module.css";
import styles from "./PreferencesScreen.module.css";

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
};

// The agent polls every 2 seconds, so a request older than this means it is
// not running.
function waitedLong(requestedAt: string): boolean {
  return Date.now() - new Date(requestedAt).getTime() > 20_000;
}

function shortSha(sha: string): string {
  return sha.slice(0, 7);
}

function LogTail({ name }: { name: string }) {
  const log = useUpdaterLog(name);
  const lines = (log.data?.text ?? "").trimEnd().split("\n");
  return (
    <pre
      className={styles.hint}
      aria-label="Update log"
      style={{ overflow: "auto", maxHeight: 240 }}
    >
      {lines.slice(-40).join("\n")}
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

  return (
    <section className={styles.group} aria-labelledby="pref-update-heading">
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
      {running && (
        <div role="status">
          {reconnecting
            ? "Reconnecting…"
            : stateRunning
              ? (stateLabels[status.state] ?? status.state)
              : `Update requested, waiting for the updater (${shortSha(requested?.sha ?? "")})`}
          {stateRunning && status.sha !== undefined && status.sha !== ""
            ? ` (${shortSha(status.sha)})`
            : ""}
        </div>
      )}
      {!stateRunning && requested !== undefined && waitedLong(requested.requested_at) && (
        <div className={styles.hint}>
          The updater has not picked it up yet. Check that its launchd agent is running (launchctl
          print gui/$(id -u)/com.ksoichiro.fuda-updater).
        </div>
      )}
      {!running && status.state === "succeeded" && (
        <div role="status">Updated to {status.to_version}.</div>
      )}
      {!running && (status.state === "failed" || status.state === "rolled_back") && (
        <div role="alert" className={styles.error}>
          {status.state === "rolled_back" ? "Rolled back: " : "Failed: "}
          {status.message}
        </div>
      )}
      {latestLog !== null &&
        (running || status.state === "failed" || status.state === "rolled_back") && (
          <LogTail name={latestLog} />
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
      {check.isError && (
        <div role="alert" className={styles.error}>
          {errorMessage(check.error)}
        </div>
      )}
      {check.isSuccess && !running && (
        <div role="status" data-testid="update-check-result">
          {check.data.advanced ? `main moved to ${shortSha(check.data.sha)}.` : check.data.message}
        </div>
      )}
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
