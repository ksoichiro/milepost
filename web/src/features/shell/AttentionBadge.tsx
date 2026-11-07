// A count of the sessions that wait for the owner. Nothing is drawn for 0, like
// the Refine indicator that disappears when no run is left.
export function AttentionBadge({ count, className }: { count: number; className?: string }) {
  if (count === 0) return null;
  return (
    <span
      className={className}
      role="img"
      aria-label={`Needs you: ${count}`}
      data-testid="attention"
    >
      {count}
    </span>
  );
}
