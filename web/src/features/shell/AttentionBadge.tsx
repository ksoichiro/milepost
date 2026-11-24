// A count of the sessions that wait for the owner. Nothing is drawn for 0, like
// the Refine indicator that disappears when no run is left.
// The label names what the count is, for a count that is not about sessions.
export function AttentionBadge({
  count,
  className,
  label = "Needs you",
}: {
  count: number;
  className?: string;
  label?: string;
}) {
  if (count === 0) return null;
  return (
    <span
      className={className}
      role="img"
      aria-label={`${label}: ${count}`}
      data-testid="attention"
    >
      {count}
    </span>
  );
}
