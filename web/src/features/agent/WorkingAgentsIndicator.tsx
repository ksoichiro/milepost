import { Link } from "@tanstack/react-router";
import { Bot } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties } from "react";
import { createPortal } from "react-dom";
import { useWorkingAgents } from "../../api/queries";
import styles from "../refine/RefineIndicator.module.css";

type Variant = "rail" | "topbar";

function elapsed(since: string, now: number): string {
  const seconds = Math.max(0, Math.floor((now - new Date(since).getTime()) / 1000));
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, "0")}`;
}

// Same placement rules as RefineIndicator: fixed from the trigger's rectangle
// because the rail scrolls, and portaled so the rail's stacking context does
// not hide the panel below the task list.
function panelPosition(variant: Variant, rect: DOMRect): CSSProperties {
  return variant === "rail"
    ? { left: rect.right + 8, bottom: window.innerHeight - rect.bottom }
    : { top: rect.bottom + 4, right: window.innerWidth - rect.right };
}

// How many agents run across all projects, so the owner can judge whether
// another one fits on this machine. It looks like RefineIndicator and shares
// its styles.
export function WorkingAgentsIndicator({ variant }: { variant: Variant }) {
  const working = useWorkingAgents();
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<CSSProperties>({});
  const [now, setNow] = useState(() => Date.now());
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLUListElement>(null);
  const visible = working.length > 0;
  const shown = open && visible;
  // Without this the popover would reopen by itself when a later agent starts.
  if (open && !visible) setOpen(false);

  useEffect(() => {
    if (!shown) return;
    const timer = setInterval(() => setNow(Date.now()), 1000);
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!root.current?.contains(target) && !panel.current?.contains(target)) setOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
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

  const summary = `${working.length} ${working.length === 1 ? "agent" : "agents"} working`;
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
        <Bot size={size} aria-hidden />
        <span className={styles.badge} aria-hidden>
          {working.length}
        </span>
      </button>
      {shown &&
        createPortal(
          <ul ref={panel} className={styles.panel} style={position} aria-label="Agents working">
            {working.map((agent) => (
              <li key={agent.session_id}>
                <Link
                  to="/p/$prefix/tasks/$id"
                  params={{ prefix: agent.project_prefix, id: agent.display_id }}
                  search={true}
                  className={styles.row}
                  onClick={() => setOpen(false)}
                >
                  <span className={styles.id}>{agent.display_id}</span>
                  <span className={styles.title}>{agent.title}</span>
                  <span className={styles.time}>{elapsed(agent.started_at, now)}</span>
                </Link>
              </li>
            ))}
          </ul>,
          document.body,
        )}
    </div>
  );
}
