import styles from "./InstanceBadge.module.css";

export function InstanceBadge({ label }: { label: string | null }) {
  if (label === null) return null;
  return (
    <span className={styles.badge} data-testid="instance-badge" title={label}>
      {label}
    </span>
  );
}
