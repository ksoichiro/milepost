import { Link } from "@tanstack/react-router";
import { useRef, useState } from "react";
import {
  errorMessage,
  useCancelRunnerJob,
  useRetryRunnerUpdate,
  useSetRunnerDefaults,
  useSetRunnerEnabled,
  useSetRunnerLimit,
} from "../../api/mutations";
import { useRunnerDefaults, useRunnerJobs, useRunners } from "../../api/queries";
import type { Runner, RunnerJob } from "../../api/types";
import { Select } from "../../components/Select";
import { Skeleton } from "../../components/Skeleton";
import { isFull, loadMeters, runnerSlots, workingText } from "../runners/capacity";
import { RunnerOrderList } from "../runners/RunnerOrderList";
import {
  LOCAL_RUNNER,
  canCancelJob,
  jobLabel,
  runnerLabel,
  runnerStatusText,
  updateText,
  waitReason,
} from "../runners/runnerText";
import { stateLabel } from "../agent/stateLabel";
import { AddRunnerDialog } from "./AddRunnerDialog";
import styles from "./PreferencesScreen.module.css";
import { RevokeRunnerDialog } from "./RevokeRunnerDialog";
import own from "./RunnersSection.module.css";

const toolNames = ["claude", "codex", "git", "gh"] as const;

function toolText(name: string, runner: Runner): string {
  const tool = runner.capabilities.tools?.[name];
  if (tool === undefined || !tool.found) return `${name} not found`;
  // git and gh answer with a sentence ("git version 2.55.0").
  const version = tool.version?.match(/\d+(\.\d+)+\S*/)?.[0] ?? tool.version;
  const parts = [version === undefined ? name : `${name} ${version}`];
  if (tool.signed_in === false) parts.push("not signed in");
  return parts.join(", ");
}

// A link to the task a job is for. The session opens its Agent tab.
function TaskLink({ id, session }: { id: string; session?: string }) {
  return (
    <Link
      to="/p/$prefix/tasks/$id"
      params={{ prefix: id.slice(0, id.lastIndexOf("-")), id }}
      search={session === undefined ? {} : { tab: "agent", session }}
      className={own.link}
    >
      {id}
    </Link>
  );
}

function JobRow({ job }: { job: RunnerJob }) {
  const cancel = useCancelRunnerJob();
  const label = jobLabel(job);
  const id = job.display_id;
  return (
    <li className={own.job}>
      <span className={own.jobText}>
        {label}
        {id !== undefined ? (
          <>
            {" "}
            <TaskLink id={id} session={job.session_id} />
          </>
        ) : (
          job.project_prefix !== undefined && ` ${job.project_prefix}`
        )}
        {job.state === "waiting" && job.wait !== undefined && (
          <span className={styles.hint}> {waitReason(job.wait)}</span>
        )}
      </span>
      {canCancelJob(job) && (
        <button
          type="button"
          className={own.small}
          aria-label={`Cancel ${label}${id === undefined ? "" : ` ${id}`}`}
          disabled={cancel.isPending}
          onClick={() => cancel.mutate(job.id)}
        >
          Cancel
        </button>
      )}
    </li>
  );
}

const MAX_LIMIT = 100;

// Saves by itself, since a row has no Save button: on Enter and when the owner
// leaves the field. Empty is no limit.
function LimitField({ runner, label }: { runner: Runner; label: string }) {
  const save = useSetRunnerLimit();
  const input = useRef<HTMLInputElement>(null);
  const stored = runner.max_sessions === 0 ? "" : String(runner.max_sessions);
  // null follows the server, which another window may have changed.
  const [draft, setDraft] = useState<string | null>(null);
  const [invalid, setInvalid] = useState(false);

  function commit() {
    if (draft === null || save.isPending) return;
    const max = draft === "" ? 0 : Number(draft);
    // A text that is no number reads as empty, which must not remove the limit.
    const unreadable = input.current?.validity.badInput === true;
    if (unreadable || !Number.isInteger(max) || max < 0 || max > MAX_LIMIT) {
      setInvalid(true);
      return;
    }
    if (max === runner.max_sessions) {
      setDraft(null);
      return;
    }
    // A number entered since then stays.
    const settled = () => setDraft((now) => (now === draft ? null : now));
    save.mutate({ name: runner.name, max }, { onSettled: settled });
  }

  return (
    // noValidate: the message below says what may be entered.
    <form
      className={own.limit}
      noValidate
      onSubmit={(event) => {
        event.preventDefault();
        commit();
      }}
    >
      <label>
        At most{" "}
        <input
          ref={input}
          className={`${styles.input} ${own.limitInput}`}
          type="number"
          min={1}
          max={MAX_LIMIT}
          step={1}
          placeholder="any"
          aria-label={`Most agents working at once on ${label}`}
          aria-invalid={invalid || undefined}
          value={draft ?? stored}
          readOnly={save.isPending}
          onChange={(event) => {
            setDraft(event.target.value);
            setInvalid(false);
          }}
          onBlur={commit}
        />{" "}
        at once
      </label>
      {invalid && (
        <span className={styles.error} role="alert">
          Enter a number from 1 to {MAX_LIMIT}, or leave it empty for no limit.
        </span>
      )}
    </form>
  );
}

function UpdateLine({ runner, jobs, label }: { runner: Runner; jobs: number; label: string }) {
  const retry = useRetryRunnerUpdate();
  const { update } = runner;
  if (update === undefined) return null;
  const text = updateText(runner, jobs);
  const failed = update.state === "failed";
  return (
    <div className={own.update} data-failed={failed || undefined}>
      {update.commit !== undefined && (
        <code title={update.commit}>{update.commit.slice(0, 12)}</code>
      )}
      {text !== undefined && <span className={own.updateText}>{text}</span>}
      {failed && (
        <button
          type="button"
          className={own.small}
          aria-label={`Retry the update of ${label}`}
          title="Tries the version of the server again"
          disabled={retry.isPending}
          onClick={() => retry.mutate(runner.name)}
        >
          Retry
        </button>
      )}
      {/* The runner learns it from its next heartbeat. Until then the row still
          shows the failure. */}
      {failed && retry.isSuccess && <span role="status">Retry requested</span>}
    </div>
  );
}

function RunnerRow({
  runner,
  jobs,
  onNewCode,
  onRevoke,
}: {
  runner: Runner;
  jobs: RunnerJob[];
  onNewCode(): void;
  onRevoke(): void;
}) {
  const setEnabled = useSetRunnerEnabled();
  const local = runner.name === LOCAL_RUNNER;
  const label = runnerLabel(runner.name);
  const sessions = runner.sessions ?? [];
  const connected = runner.status !== "not_connected";
  const meters = loadMeters(runner.load);
  return (
    <li className={own.runner} aria-label={label}>
      <div className={own.head}>
        <strong className={own.name}>{label}</strong>
        <span className={own.status} data-status={runner.status}>
          {runnerStatusText(runner)}
        </span>
        <span className={own.actions}>
          {!connected && !local && (
            <button type="button" className={own.small} onClick={onNewCode}>
              New code
            </button>
          )}
          <button
            type="button"
            className={own.small}
            aria-label={`${runner.enabled ? "Disable" : "Enable"} ${label}`}
            title={
              runner.enabled
                ? "Gives it no new work and keeps the registration"
                : "Gives it work again"
            }
            disabled={setEnabled.isPending}
            onClick={() => setEnabled.mutate({ name: runner.name, enabled: !runner.enabled })}
          >
            {runner.enabled ? "Disable" : "Enable"}
          </button>
          {!local && (
            <button
              type="button"
              className={`${own.small} ${styles.danger}`}
              aria-label={`Revoke ${label}`}
              onClick={onRevoke}
            >
              Revoke
            </button>
          )}
        </span>
      </div>
      {/* The key forgets a requested retry once the runner reports a new state. */}
      <UpdateLine key={runner.update?.state} runner={runner} jobs={jobs.length} label={label} />
      {connected && runner.capabilities.tools !== undefined && (
        <ul className={own.tools} aria-label={`Tools of ${label}`}>
          {toolNames.map((name) => (
            <li
              key={name}
              data-missing={
                runner.capabilities.tools?.[name]?.found !== true ||
                runner.capabilities.tools[name].signed_in === false ||
                undefined
              }
            >
              {toolText(name, runner)}
            </li>
          ))}
        </ul>
      )}
      {meters.length > 0 && (
        <ul className={own.load} aria-label={`Load of ${label}`}>
          {meters.map(({ text, percent }) => (
            <li key={text.slice(0, text.indexOf(" "))}>
              <span>{text}</span>
              {/* The text says the same. One color for any value, since a high
                  load stops nothing. */}
              <span className={own.track} aria-hidden>
                <span className={own.fill} style={{ width: `${Math.min(percent, 100)}%` }} />
              </span>
            </li>
          ))}
        </ul>
      )}
      <div className={own.slots}>
        <span data-full={isFull(runnerSlots([runner], runner.name)) || undefined}>
          {workingText(runner)}
        </span>
        <LimitField runner={runner} label={label} />
      </div>
      {(sessions.length > 0 || jobs.length > 0) && (
        <ul className={own.jobs} aria-label={`Running on ${label}`}>
          {sessions.map((session) => (
            <li key={session.session_id} className={own.job}>
              <span className={own.jobText}>
                {session.kind === "chat" ? "Ask" : "Agent"}{" "}
                {session.kind === "task" ? (
                  <TaskLink id={session.display_id} session={session.session_id} />
                ) : (
                  session.title
                )}
                <span className={styles.hint}> {stateLabel(session.state, false)}</span>
              </span>
            </li>
          ))}
          {jobs.map((job) => (
            <JobRow key={job.id} job={job} />
          ))}
        </ul>
      )}
    </li>
  );
}

function DefaultRunners({ runners }: { runners: Runner[] }) {
  const defaults = useRunnerDefaults();
  const save = useSetRunnerDefaults();
  if (defaults.data === undefined) {
    return (
      <div className={styles.field}>
        <h3 className={styles.minorHeading}>Default runners</h3>
        {defaults.isError ? (
          <span className={styles.error} role="alert">
            Could not load the default runners: {errorMessage(defaults.error)}
          </span>
        ) : (
          <Skeleton rows={1} />
        )}
      </div>
    );
  }
  const names = defaults.data.map((runner) => runner.name);
  const rest = runners.filter((runner) => !names.includes(runner.name));
  return (
    <div className={styles.field}>
      <h3 className={styles.minorHeading}>Default runners</h3>
      <span className={styles.hint}>
        For work that belongs to no repository, such as AI search. The first one that is online is
        used. With none listed this server does it.
      </span>
      <RunnerOrderList
        label="Default runners"
        names={names}
        disabled={save.isPending}
        onChange={(next) => save.mutate(next)}
      />
      {rest.length > 0 && (
        <Select
          aria-label="Add a default runner"
          className={own.add}
          value=""
          placeholder="Add a runner…"
          disabled={save.isPending}
          onChange={(name) => save.mutate([...names, name])}
          options={rest.map((runner) => ({ value: runner.name, label: runnerLabel(runner.name) }))}
        />
      )}
    </div>
  );
}

export function RunnersSection() {
  const runners = useRunners();
  const jobs = useRunnerJobs();
  // The name of a runner to make a new code for, or "" to add one.
  const [adding, setAdding] = useState<string | null>(null);
  const [revoking, setRevoking] = useState<string | null>(null);
  const list = runners.data ?? [];
  const waiting = jobs.data?.waiting ?? [];
  const running = jobs.data?.running ?? [];
  const revoked = list.find((runner) => runner.name === revoking);
  const remote = list.some((runner) => runner.name !== LOCAL_RUNNER);

  return (
    <section id="runners" className={styles.group} aria-labelledby="pref-runners-heading">
      <h2 id="pref-runners-heading" className={styles.groupHeading}>
        Runners
      </h2>
      <span className={styles.hint}>
        The machines that run Refine, Ask and agents. Add one when the repositories and Claude Code
        are on another machine than this server. Each project chooses its runners in its Settings.
      </span>
      {runners.isError && (
        <span className={styles.error} role="alert">
          {errorMessage(runners.error)}
        </span>
      )}
      {runners.isPending && <Skeleton rows={2} />}
      <ul className={own.list} aria-label="Runners">
        {list.map((runner) => (
          <RunnerRow
            key={runner.id}
            runner={runner}
            jobs={running.filter((job) => job.runner === runner.name)}
            onNewCode={() => setAdding(runner.name)}
            onRevoke={() => setRevoking(runner.name)}
          />
        ))}
      </ul>
      <div>
        <button type="button" className={styles.button} onClick={() => setAdding("")}>
          Add runner
        </button>
      </div>
      {waiting.length > 0 && (
        <div className={styles.field}>
          <h3 className={styles.minorHeading}>Waiting for a runner</h3>
          <ul className={own.jobs} aria-label="Waiting for a runner">
            {waiting.map((job) => (
              <JobRow key={job.id} job={job} />
            ))}
          </ul>
        </div>
      )}
      {remote && <DefaultRunners runners={list} />}
      {adding !== null && (
        <AddRunnerDialog renew={adding} runners={list} onClose={() => setAdding(null)} />
      )}
      {revoked !== undefined && (
        <RevokeRunnerDialog runner={revoked} onClose={() => setRevoking(null)} />
      )}
    </section>
  );
}
