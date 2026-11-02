import { Link, useRouterState } from "@tanstack/react-router";
import { MessageSquare } from "lucide-react";
import type { JSX } from "react";
import { useViewport } from "../../lib/useViewport";
import styles from "./AskFab.module.css";

// The phone's way into the new-chat form, a smaller twin of the "New task"
// button. The task detail and the Ask pages leave it out, as the "New task"
// button is left out under the detail.
export function AskFab({
  prefix,
  stacked,
}: {
  prefix: string;
  stacked: boolean;
}): JSX.Element | null {
  const phone = useViewport() === "phone";
  const hidden = useRouterState({
    select: (s) => /^\/p\/[^/]+\/(tasks|ask)(\/|$)/.test(s.location.pathname),
  });
  if (!phone || hidden) return null;
  return (
    <Link
      to="/p/$prefix/ask"
      params={{ prefix }}
      search={{ new: true }}
      className={stacked ? `${styles.fab} ${styles.stacked}` : styles.fab}
      // Toast.module.css moves toasts above these.
      data-fab=""
      data-fab-stacked={stacked ? "" : undefined}
      aria-label="Ask about this project"
    >
      <MessageSquare size={18} aria-hidden />
    </Link>
  );
}
