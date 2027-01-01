import * as DropdownMenu from "@radix-ui/react-dropdown-menu";
import { ChevronDown } from "lucide-react";
import { useEffect, useState } from "react";
import { useStartRefine, useStopRefinement } from "../../api/mutations";
import { useProjectRefineStatus, useRefineStatus } from "../../api/queries";
import type { TaskDetail } from "../../api/types";
import { RunnerWaitNotice } from "../runners/RunnerWaitNotice";
import styles from "../task-detail/TaskHeader.module.css";
import { BACKEND_LABELS, isBackend, type Backend } from "./backends";
import menu from "./RefineButton.module.css";

function elapsed(since: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - new Date(since).getTime()) / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

function useRefineWait(refinementId: string | undefined) {
  const status = useRefineStatus();
  return status.data?.running?.find((run) => run.refinement_id === refinementId)?.runner_wait;
}

// Why a refine has not begun, when it waits for a runner. The reason is a
// sentence, too long for the header the button is in.
export function RefineWaitNotice({ task }: { task: TaskDetail }) {
  const stop = useStopRefinement();
  const running = task.refinements?.find((run) => run.state === "running");
  const wait = useRefineWait(running?.id);
  if (running === undefined || wait === undefined) return null;
  return (
    <RunnerWaitNotice
      what="Refine"
      wait={wait}
      canceling={stop.isPending}
      onCancel={() =>
        stop.mutate({ id: task.display_id, prefix: task.prefix, refinementId: running.id })
      }
    />
  );
}

export function RefineButton({ task }: { task: TaskDetail }) {
  const status = useProjectRefineStatus(task.prefix);
  const start = useStartRefine(task.display_id);
  const stop = useStopRefinement();
  const running = task.refinements?.find((run) => run.state === "running");
  // Counted from started_at like the indicator, so both clocks agree: it
  // includes the wait for a free slot. process_started_at only tells whether
  // the process has begun.
  const startedAt = running?.started_at ?? null;
  const processStarted = running?.process_started_at != null;

  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!processStarted) return;
    // No timer ran while the run waited, so `now` is stale when the process
    // begins. Refresh it right away rather than after the first full second.
    const first = setTimeout(() => setNow(Date.now()), 0);
    const timer = setInterval(() => setNow(Date.now()), 1000);
    return () => {
      clearTimeout(first);
      clearInterval(timer);
    };
  }, [processStarted]);

  const busy = running !== undefined || start.isPending;
  // While the status is loading the button stays enabled; the server refuses
  // an unavailable start anyway.
  const unavailable = status.data?.available === false;
  const backends = (status.data?.backends ?? []).flatMap((entry) =>
    isBackend(entry.name) ? [{ ...entry, name: entry.name }] : [],
  );
  const usable = backends.filter((entry) => entry.available);
  // One click keeps the old behavior: the server default runs. When that CLI
  // is missing the click names the one that was found instead of failing. The
  // menu is only for the occasional run on the other CLI.
  const defaultName = status.data?.default_backend;
  const primary: Backend | undefined =
    usable.find((entry) => entry.name === defaultName)?.name ?? usable[0]?.name;
  const label = !busy
    ? "Refine"
    : !processStarted || startedAt === null
      ? "Waiting..."
      : `Refining... ${elapsed(startedAt, now)}`;
  const wait = useRefineWait(running?.id);
  const choosable = backends.length > 1;
  const primaryTitle =
    unavailable || primary === undefined || !choosable
      ? undefined
      : `Refine with ${BACKEND_LABELS[primary]}`;

  return (
    <span className={menu.group}>
      <button
        type="button"
        className={styles.action}
        disabled={busy || unavailable}
        title={unavailable ? status.data?.reason : primaryTitle}
        onClick={() => start.mutate(primary)}
      >
        {label}
      </button>
      {choosable && (
        <DropdownMenu.Root>
          <DropdownMenu.Trigger
            className={styles.action}
            aria-label="Choose what refines"
            disabled={busy || unavailable}
          >
            <ChevronDown size={12} aria-hidden />
          </DropdownMenu.Trigger>
          <DropdownMenu.Portal>
            <DropdownMenu.Content className={menu.content} align="end" sideOffset={4}>
              {backends.map((entry) => (
                <DropdownMenu.Item
                  key={entry.name}
                  className={menu.item}
                  disabled={!entry.available}
                  title={entry.available ? undefined : entry.reason}
                  onSelect={() => start.mutate(entry.name)}
                >
                  Refine with {BACKEND_LABELS[entry.name]}
                </DropdownMenu.Item>
              ))}
            </DropdownMenu.Content>
          </DropdownMenu.Portal>
        </DropdownMenu.Root>
      )}
      {running !== undefined && wait === undefined && (
        // No confirmation: stopping is cheap and Retry starts it again.
        <button
          type="button"
          className={styles.action}
          disabled={stop.isPending}
          onClick={() =>
            stop.mutate({ id: task.display_id, prefix: task.prefix, refinementId: running.id })
          }
        >
          Stop
        </button>
      )}
    </span>
  );
}
