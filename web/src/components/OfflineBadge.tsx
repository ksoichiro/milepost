import { WifiOff } from "lucide-react";
import { useOnline } from "../lib/online";
import styles from "./OfflineBadge.module.css";

export function OfflineBadge({ compact = false }: { compact?: boolean }) {
  const online = useOnline();
  if (online) return null;
  return (
    <span className={styles.badge} role="status" aria-label="Offline" title="Offline">
      <WifiOff size={14} aria-hidden />
      {!compact && "Offline"}
    </span>
  );
}
