import { useState } from "react";
import { useQueueEntries } from "./queue";

// Whether the panel is open. It closes with the last entry: left open, it would
// pop up by itself when the next write is queued.
export function useQueuePanel() {
  const empty = useQueueEntries().length === 0;
  const [open, setOpen] = useState(false);
  if (open && empty) setOpen(false);
  return [open, setOpen] as const;
}
