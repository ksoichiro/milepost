import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useRef, useState } from "react";
import { DialogContent } from "../../components/DialogContent";
import type { components } from "../../api/schema";
import { errorMessage, useCheckUpdates, useRequestUpdate } from "../../api/mutations";
import { queryKeys, updaterFinal, useUpdater, useUpdaterLog } from "../../api/queries";
import dialogStyles from "../agent/StartDialog.module.css";
import styles from "./PreferencesScreen.module.css";
import panel from "./UpdaterSection.module.css";

const stateLabels: Record<string, string> = {
  downloading: "Downloading",
  checking: "Checking",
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

// Both service managers start the updater within seconds, so a request older
// than this means that nothing looks for it.
const pickUpMs = 20_000;

const pickUpHints: Record<string, string> = {
  launchd: "Check that its launchd agent is running (launchctl list | grep updater).",
  systemd:
    "Check on the server that systemctl --user status milepost-updater.path says active, and read journalctl --user -u milepost-updater.",
};

// Polls that bring the same answer do not render the page again, so the hint
// needs a timer of its own to appear.
function PickUpHint({ requestedAt, manager }: { requestedAt: string; manager: string }) {
  const [late, setLate] = useState(false);
  useEffect(() => {
    const left = new Date(requestedAt).getTime() + pickUpMs - Date.now();
    const timer = setTimeout(() => setLate(true), Math.max(0, left));
    return () => clearTimeout(timer);
  }, [requestedAt]);
  if (!late) return null;
  return (
    <span className={styles.hint}>
      The updater has not picked it up yet. {pickUpHints[manager]}
    </span>
  );
}

type Build = components["schemas"]["UpdaterBuild"];

// What the latest build is to the running one.
function Distance({ build, current }: { build: Build; current: boolean }) {
  let text = "";
  if (current) text = "Up to date";
  else if (build.newer > 0)
    text = `${build.newer} ${build.newer === 1 ? "commit" : "commits"} newer`;
  else if (build.newer < 0) text = "Older than the running build";
  return (
    <>
      {text}
      {text !== "" && build.compare_url !== "" && ", "}
      {build.compare_url !== "" && (
        <a href={build.compare_url} target="_blank" rel="noreferrer">
          {text === "" ? "See changes" : "see changes"}
        </a>
      )}
    </>
  );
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

// "Server update": asks the updater, a process of its own, to install a build of
// main that CI published. Hidden when the server has no [updater] enabled = true.
export function UpdaterSection() {
  const updater = useUpdater();
  const request = useRequestUpdate();
  const check = useCheckUpdates();
  const [confirming, setConfirming] = useState(false);
  const queryClient = useQueryClient();
  const info = updater.data;
  const version = info?.version;
  // The notice that offers a reload follows the version of the health endpoint,
  // which is otherwise read only every 30 seconds.
  useEffect(() => {
    if (version) void queryClient.invalidateQueries({ queryKey: queryKeys.serverVersion });
  }, [version, queryClient]);
  if (info === undefined || !info.configured) return null;

  const { status, latest } = info;
  const work = info.running_work ?? [];
  const waitingRunners = info.waiting_runners ?? [];
  const restartSessions = info.restart_sessions ?? [];
  const requested = info.requested;
  const stateRunning = !updaterFinal(status.state);
  // A request the updater has not picked up yet is also "in progress".
  const running = stateRunning || requested !== undefined;
  // A failed fetch while an update runs is the restart, not an error.
  const reconnecting = updater.isError && running;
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
        Installs the newest build of main that passed CI. Just after a merge it can take about 10
        minutes to appear. If the new server does not start, the old one comes back by itself.
      </span>
      <div className={styles.field}>
        <span>Running</span>
        <span data-testid="update-running-version" className={styles.binary}>
          {info.version} {info.subject}
        </span>
      </div>
      <div className={styles.field}>
        <span>Latest build</span>
        {latest !== undefined && (
          <>
            <span data-testid="update-latest" className={styles.binary}>
              {latest.version} {latest.subject}
            </span>
            <span className={styles.hint} data-testid="update-distance">
              <Distance build={latest} current={latest.sha === info.sha} />
            </span>
          </>
        )}
        {info.latest_error !== "" && (
          <span className={styles.hint}>The last look for builds failed: {info.latest_error}</span>
        )}
        {latest === undefined && info.latest_error === "" && (
          <span className={styles.hint}>Not known yet</span>
        )}
      </div>
      {info.service_files_command !== "" && (
        <div className={styles.field} role="note">
          <span>The service files changed</span>
          <span className={styles.hint}>
            An update does not replace them. From a checkout of main on a Mac, run{" "}
            <code>{info.service_files_command}</code>.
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
          disabled={running || latest === undefined || !latest.available}
          onClick={() => setConfirming(true)}
        >
          Update
        </button>
      </div>
      <div className={panel.panel}>
        <div
          className={failedState ? `${panel.statusRow} ${panel.statusFailed}` : panel.statusRow}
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
          ) : !stateRunning && requested !== undefined ? (
            <PickUpHint
              key={requested.requested_at}
              requestedAt={requested.requested_at}
              manager={info.service_manager}
            />
          ) : check.isSuccess && !running ? (
            <span data-testid="update-check-result">
              {check.data.changed
                ? `Found a new build: ${shortSha(check.data.sha)} ${check.data.subject}`
                : `No new build. The latest is ${shortSha(check.data.sha)}.`}
            </span>
          ) : null}
        </div>
      </div>
      {confirming && latest !== undefined && (
        <Dialog.Root
          open
          onOpenChange={(open) => !open && !request.isPending && setConfirming(false)}
        >
          <Dialog.Portal>
            <Dialog.Overlay className={dialogStyles.overlay} />
            <DialogContent
              className={`${dialogStyles.dialog} ${dialogStyles.reviewDialog}`}
              aria-describedby={undefined}
            >
              <Dialog.Title className={dialogStyles.title}>Update the server?</Dialog.Title>
              <div className={dialogStyles.form}>
                <p>
                  Install <code>{shortSha(latest.sha)}</code> {latest.subject} and restart the
                  server. Open pages reconnect by themselves. Agent sessions and jobs on runners go
                  on.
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
                {waitingRunners.length > 0 && (
                  <div>
                    <p>These runners get no jobs until they are updated too:</p>
                    <ul aria-label="Runners to update">
                      {waitingRunners.map((name) => (
                        <li key={name}>{name}</li>
                      ))}
                    </ul>
                  </div>
                )}
                {restartSessions.length > 0 && (
                  <div>
                    <p>Restart these sessions after the update:</p>
                    <ul aria-label="Sessions to restart">
                      {restartSessions.map((s) => (
                        <li key={s.session_id}>
                          {[s.display_id, s.title].filter(Boolean).join(" ") || "Chat"} ({s.runner})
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
                      request.mutate(latest.sha, { onSuccess: () => setConfirming(false) })
                    }
                  >
                    {work.length > 0 ? "Update anyway" : "Update"}
                  </button>
                </div>
              </div>
            </DialogContent>
          </Dialog.Portal>
        </Dialog.Root>
      )}
    </section>
  );
}
