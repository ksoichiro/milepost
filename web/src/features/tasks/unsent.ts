import { useQueueEntries } from "../../offline/queue";
import type { CreateEntry } from "../../offline/types";

// The tasks created in this project that the server does not have yet. The
// prefix comes from the URL, where its case is free.
export function useUnsentTasks(prefix: string): CreateEntry[] {
  return useQueueEntries().filter(
    (entry): entry is CreateEntry =>
      entry.kind === "create" && entry.prefix.toUpperCase() === prefix.toUpperCase(),
  );
}
