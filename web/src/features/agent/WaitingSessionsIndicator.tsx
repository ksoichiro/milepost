import { Link } from "@tanstack/react-router";
import { BellRing } from "lucide-react";
import { useEffect, useRef, useState, type CSSProperties } from "react";
import { createPortal } from "react-dom";
import { useWaitingSessions } from "../../api/queries";
import { panelPosition } from "../refine/panelPosition";
import styles from "../refine/RefineIndicator.module.css";
import { TaskId } from "../../components/TaskId";
import { waitingLabel } from "./stateLabel";

type Variant = "rail" | "topbar";

// The task sessions and chats of every project that wait for the owner, so
// one click reaches each without opening the projects in turn. It looks like
// WorkingAgentsIndicator and shares its styles.
export function WaitingSessionsIndicator({ variant }: { variant: Variant }) {
  const waiting = useWaitingSessions();
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<CSSProperties>({});
  const root = useRef<HTMLDivElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLUListElement>(null);
  const visible = waiting.length > 0;
  const shown = open && visible;
  // Without this the popover would reopen by itself when a later session waits.
  if (open && !visible) setOpen(false);

  useEffect(() => {
    if (!shown) return;
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node;
      if (!root.current?.contains(target) && !panel.current?.contains(target)) setOpen(false);
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape" && !event.defaultPrevented) {
        // The shortcuts listen on window, after this, and skip a handled key;
        // otherwise the same Escape would close the task detail too.
        event.preventDefault();
        setOpen(false);
        trigger.current?.focus();
      }
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [shown]);

  if (!visible) return null;

  const summary = `${waiting.length} ${waiting.length === 1 ? "session" : "sessions"} waiting for you`;
  const size = variant === "rail" ? 16 : 18;
  const close = () => setOpen(false);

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
          setOpen((value) => !value);
        }}
      >
        <BellRing size={size} aria-hidden />
        <span className={styles.badge} aria-hidden>
          {waiting.length}
        </span>
      </button>
      {shown &&
        createPortal(
          <ul
            ref={panel}
            className={styles.panel}
            style={position}
            aria-label="Sessions waiting for you"
          >
            {waiting.map((item) => {
              const content = (
                <>
                  {item.kind === "chat" ? (
                    <span className={styles.id}>
                      {item.project_prefix === "" ? "Help" : `${item.project_prefix} Ask`}
                    </span>
                  ) : (
                    <TaskId id={item.display_id} />
                  )}
                  <span className={styles.title}>{item.title}</span>
                  <span className={styles.time}>{waitingLabel(item)}</span>
                </>
              );
              return (
                <li key={item.session_id}>
                  {item.kind === "chat" && item.project_prefix === "" ? (
                    <Link
                      to="/help/$sessionId"
                      params={{ sessionId: item.session_id }}
                      className={styles.row}
                      onClick={close}
                    >
                      {content}
                    </Link>
                  ) : item.kind === "chat" ? (
                    <Link
                      to="/p/$prefix/ask/$sessionId"
                      params={{ prefix: item.project_prefix, sessionId: item.session_id }}
                      className={styles.row}
                      onClick={close}
                    >
                      {content}
                    </Link>
                  ) : (
                    <Link
                      to="/p/$prefix/tasks/$id"
                      params={{ prefix: item.project_prefix, id: item.display_id }}
                      search={true}
                      className={styles.row}
                      onClick={close}
                    >
                      {content}
                    </Link>
                  )}
                </li>
              );
            })}
          </ul>,
          document.body,
        )}
    </div>
  );
}
