import { WifiOff } from "lucide-react";
import { useOnline } from "../lib/online";
import styles from "./OfflineBadge.module.css";

export function OfflineBadge() {
  const online = useOnline();
  if (online) return null;
  return (
    <span className={styles.badge} role="status">
      <WifiOff size={14} aria-hidden />
      Offline
    </span>
  );
}
