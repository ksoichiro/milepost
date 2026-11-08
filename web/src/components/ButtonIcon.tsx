import type { LucideIcon } from "lucide-react";
import styles from "./ButtonIcon.module.css";

// A decorative icon placed before a button label. It is aria-hidden so the
// accessible name stays the visible label. The margin (not a flex gap) keeps
// it working in buttons that are inline, inline-flex or flex.
export function ButtonIcon({ icon: Icon }: { icon: LucideIcon }) {
  return <Icon size={14} aria-hidden="true" className={styles.icon} />;
}
