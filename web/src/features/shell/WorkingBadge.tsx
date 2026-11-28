import { Loader } from "lucide-react";

// A count of the sessions that are working, with the icon of the Working badge
// of the task list. Nothing is drawn for 0, like AttentionBadge.
export function WorkingBadge({ count, className }: { count: number; className?: string }) {
  if (count === 0) return null;
  return (
    <span className={className} role="img" aria-label={`Working: ${count}`} data-testid="working">
      <Loader size={11} aria-hidden />
      {count}
    </span>
  );
}
