import { Link } from "@tanstack/react-router";
import { Clock, Sparkles } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties } from "react";
import { createPortal } from "react-dom";
import { useRefineStatus } from "../../api/queries";
import styles from "./RefineIndicator.module.css";

type Variant = "rail" | "topbar";

function elapsed(since: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - new Date(since).getTime()) / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

// The panel is fixed-positioned from the trigger's rectangle because the rail
// scrolls (overflow) and would clip an absolutely positioned child. It is also
// portaled to body: the sticky rail makes its own stacking context, which would
// keep the panel's z-index below positioned elements of the task list.
function panelPosition(variant: Variant, rect: DOMRect): CSSProperties {
  return variant === "rail"
    ? { left: rect.right + 8, bottom: window.innerHeight - rect.bottom }
    : { top: rect.bottom + 4, right: window.innerWidth - rect.right };
}

export function RefineIndicator({ variant }: { variant: Variant }) {
  const running = useRefineStatus().data?.running ?? [];
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<CSSProperties>({});
  const [now, setNow] = useState(() => Date.now());
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLUListElement>(null);
  const visible = running.length > 0;
  const shown = open && visible;
  // Without this the popover would reopen by itself when a later run appears.
  if (open && !visible) setOpen(false);

  useEffect(() => {
    if (!shown) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      // The panel lives outside root (portal), so both count as inside.
      if (!root.current?.contains(target) && !panel.current?.contains(target)) setOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      // A key the drag guard already handled is not handled again.
      if (event.key === "Escape" && !event.defaultPrevented) {
        setOpen(false);
        trigger.current?.focus();
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      clearInterval(timer);
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [shown]);

  if (!visible) return null;

  const waiting = running.filter((run) => run.queued).length;
  const summary = `${running.length - waiting} refining${waiting > 0 ? `, ${waiting} waiting` : ""}`;
  const size = variant === "rail" ? 16 : 18;

  return (
    <div ref={root} className={styles.root}>
      <button
        ref={trigger}
        type="button"
        className={variant === "rail" ? styles.railTrigger : styles.topbarTrigger}
        aria-label={summary}
        title={summary}
        aria-expanded={shown}
        aria-haspopup="true"
        onClick={() => {
          if (trigger.current) {
            setPosition(panelPosition(variant, trigger.current.getBoundingClientRect()));
          }
          setNow(Date.now());
          setOpen((value) => !value);
        }}
      >
        <Sparkles size={size} aria-hidden />
        <span className={styles.badge} aria-hidden>
          {running.length}
        </span>
      </button>
      {shown &&
        createPortal(
          <ul
            ref={panel}
            className={styles.panel}
            style={position}
            aria-label="Refinements in progress"
          >
            {running.map((run) => (
              <li key={run.refinement_id}>
                <Link
                  to="/p/$prefix/tasks/$id"
                  params={{ prefix: run.project_prefix, id: run.display_id }}
                  search={true}
                  className={styles.row}
                  onClick={() => setOpen(false)}
                >
                  {run.queued ? (
                    <Clock size={14} role="img" aria-label="Waiting" className={styles.state} />
                  ) : (
                    <Sparkles size={14} role="img" aria-label="Running" className={styles.state} />
                  )}
                  <span className={styles.id}>{run.display_id}</span>
                  <span className={styles.title}>{run.title}</span>
                  <span className={styles.time}>{elapsed(run.started_at, now)}</span>
                </Link>
              </li>
            ))}
          </ul>,
          document.body,
        )}
    </div>
  );
}
