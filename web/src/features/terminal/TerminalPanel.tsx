import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, Plus, Square } from "lucide-react";
import { useCallback, useEffect, useRef, useState, type CSSProperties } from "react";
import { api, ApiError, expectData } from "../../api/client";
import { queryKeys, terminalsQueryOptions } from "../../api/queries";
import type { Terminal } from "../../api/types";
import { ToolbarAction } from "../../components/ToolbarAction";
import { useViewport } from "../../lib/useViewport";
import styles from "./TerminalPanel.module.css";
import {
  hideTerminals,
  placeOf,
  samePlace,
  showsPlace,
  takeTerminalRequest,
  useTerminalState,
  type TerminalPlace,
} from "./terminalState";
import { TerminalView } from "./TerminalView";

// The one shown last, which the panel comes back to after Hide.
let lastShown: string | undefined;

type Failure = { message: string; place: TerminalPlace; another: boolean };

// The on-screen keyboard covers the page instead of making it smaller, so the
// panel takes what the keyboard leaves.
function useVisibleBox(active: boolean): CSSProperties | undefined {
  const [box, setBox] = useState<CSSProperties | undefined>(undefined);
  useEffect(() => {
    const viewport = window.visualViewport;
    if (!active || !viewport) return;
    const update = () => setBox({ top: viewport.offsetTop, height: viewport.height });
    update();
    viewport.addEventListener("resize", update);
    viewport.addEventListener("scroll", update);
    return () => {
      viewport.removeEventListener("resize", update);
      viewport.removeEventListener("scroll", update);
    };
  }, [active]);
  return active ? box : undefined;
}

function nameOf(terminal: Terminal): string {
  return terminal.task_id !== undefined && terminal.task_id !== ""
    ? terminal.task_id
    : terminal.project;
}

function endText(terminal: Terminal): string {
  if (terminal.end_reason) return `Ended: ${terminal.end_reason}`;
  if (terminal.exit_code) return `The shell ended with exit code ${terminal.exit_code}`;
  return "The shell ended";
}

export function TerminalPanel() {
  const { request } = useTerminalState();
  const queryClient = useQueryClient();
  const phone = useViewport() === "phone";
  const box = useVisibleBox(phone);
  const [active, setActive] = useState<Terminal | undefined>(undefined);
  const [fresh, setFresh] = useState<string | undefined>(undefined);
  const [opening, setOpening] = useState(false);
  const [failure, setFailure] = useState<Failure | undefined>(undefined);
  const [endFailed, setEndFailed] = useState<string | undefined>(undefined);
  const turn = useRef(0);
  const open =
    useQuery({ ...terminalsQueryOptions, refetchInterval: 10_000 }).data?.terminals ?? [];
  const shown =
    active === undefined || open.some((terminal) => terminal.id === active.id)
      ? open
      : [...open, active];

  const select = useCallback((terminal: Terminal) => {
    lastShown = terminal.id;
    setFailure(undefined);
    setEndFailed(undefined);
    // Coming back to it later draws what it has answered already.
    setFresh(undefined);
    setActive(terminal);
    showsPlace(placeOf(terminal));
  }, []);

  // another: a further shell even when the place has one.
  const show = useCallback(
    async (place: TerminalPlace, another: boolean) => {
      const mine = ++turn.current;
      setFailure(undefined);
      setOpening(true);
      try {
        let terminal: Terminal | undefined;
        let opened = false;
        if (!another) {
          const list = await queryClient.fetchQuery({ ...terminalsQueryOptions, staleTime: 0 });
          const here = (list.terminals ?? []).filter((one) => samePlace(placeOf(one), place));
          terminal = here.find((one) => one.id === lastShown) ?? here.at(-1);
        }
        if (terminal === undefined) {
          terminal = expectData(
            await api.POST("/api/v1/terminals", {
              body: "sessionId" in place ? { session_id: place.sessionId } : place,
            }),
          );
          opened = true;
          void queryClient.invalidateQueries({ queryKey: queryKeys.terminals });
        }
        if (mine === turn.current) {
          select(terminal);
          if (opened) setFresh(terminal.id);
        }
      } catch (error) {
        if (mine !== turn.current) return;
        const message = error instanceof ApiError ? error.detail : "The server does not answer";
        if (!another) setActive(undefined);
        setFailure({ message, place, another });
      } finally {
        if (mine === turn.current) setOpening(false);
      }
    },
    [queryClient, select],
  );

  useEffect(() => {
    const place = takeTerminalRequest();
    // eslint-disable-next-line react-hooks/set-state-in-effect -- a request from outside React starts it
    if (place !== undefined) void show(place, false);
  }, [request, show]);

  const update = useCallback(
    (terminal: Terminal) => {
      setActive((current) => (current?.id === terminal.id ? terminal : current));
      if (terminal.state === "ended") {
        void queryClient.invalidateQueries({ queryKey: queryKeys.terminals });
      }
    },
    [queryClient],
  );

  async function end(terminal: Terminal) {
    try {
      await api.DELETE("/api/v1/terminals/{id}", { params: { path: { id: terminal.id } } });
    } catch (error) {
      setEndFailed(error instanceof ApiError ? error.detail : "the server does not answer");
    }
  }

  const ended = active?.state === "ended";
  return (
    <section className={styles.panel} aria-label="Terminal" style={box}>
      <header className={styles.header}>
        <div className={styles.tabs}>
          {shown.map((terminal, index) => {
            const name = nameOf(terminal);
            const before = shown.slice(0, index).filter((one) => nameOf(one) === name).length;
            return (
              <button
                key={terminal.id}
                type="button"
                className={styles.tab}
                aria-current={terminal.id === active?.id ? "true" : undefined}
                onClick={() => select(terminal)}
              >
                {before === 0 ? name : `${name} (${before + 1})`}
              </button>
            );
          })}
        </div>
        {active !== undefined && (
          <span className={styles.where} title={`${active.runner}: ${active.dir}`}>
            {active.runner}: {active.dir}
          </span>
        )}
        {active !== undefined && (
          <ToolbarAction label="New terminal here">
            <button
              type="button"
              className={styles.button}
              aria-label="New"
              disabled={opening}
              onClick={() => void show(placeOf(active), true)}
            >
              <Plus size={14} aria-hidden />
            </button>
          </ToolbarAction>
        )}
        {active !== undefined && !ended && (
          <ToolbarAction label="End the shell and what runs in it">
            <button
              type="button"
              className={styles.button}
              aria-label="End"
              onClick={() => {
                setEndFailed(undefined);
                void end(active);
              }}
            >
              <Square size={14} aria-hidden />
            </button>
          </ToolbarAction>
        )}
        <ToolbarAction label="Hide (the shell goes on)">
          <button type="button" className={styles.button} aria-label="Hide" onClick={hideTerminals}>
            <ChevronDown size={14} aria-hidden />
          </button>
        </ToolbarAction>
      </header>
      {opening && (
        <p role="status" className={styles.notice}>
          Opening a terminal…
        </p>
      )}
      {failure !== undefined && (
        <div role="alert" className={styles.failure}>
          <p>No terminal: {failure.message}</p>
          <button
            type="button"
            className={styles.button}
            onClick={() => void show(failure.place, failure.another)}
          >
            Try again
          </button>
        </div>
      )}
      {endFailed !== undefined && !ended && (
        <p role="alert" className={styles.notice}>
          The terminal was not ended: {endFailed}
        </p>
      )}
      {active !== undefined && ended && (
        <p role="status" className={styles.notice}>
          {endText(active)}. New opens another one here.
        </p>
      )}
      {active !== undefined && !ended && active.silent && (
        <p role="status" className={styles.notice}>
          {active.runner} does not answer. The shell goes on when the machine is back.
        </p>
      )}
      {active !== undefined && (
        <TerminalView
          key={active.id}
          id={active.id}
          fresh={fresh === active.id}
          keyRow={phone}
          onTerminal={update}
        />
      )}
    </section>
  );
}
