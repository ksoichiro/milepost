import { useQueryClient } from "@tanstack/react-query";
import { useEffect } from "react";
import { queryKeys } from "../api/queries";
import { toast } from "../components/Toast";
import { useOnline } from "../lib/online";
import { loadQueue, useQueueEntries } from "./queue";
import { flushQueue } from "./replay";

// How often a waiting queue tries again when no event told it to.
const retryMs = 15_000;

// Mounted once, by the app shell: reads the queue from IndexedDB, asks the
// browser not to evict it, and sends it whenever there is a reason to think the
// server can be reached.
export function useOfflineSync(): void {
  const qc = useQueryClient();
  const online = useOnline();
  // A count, not a flag: a write queued behind others (to keep the order) must
  // start a flush of its own while the connection is up.
  const waiting = useQueueEntries().filter((entry) => entry.state === "pending").length;

  useEffect(() => {
    const flush = () => {
      void flushQueue(qc)
        .then((outcome) => {
          if (outcome !== undefined && outcome.sent > 0) {
            toast.info(
              outcome.sent === 1 ? "Sent 1 queued change" : `Sent ${outcome.sent} queued changes`,
            );
          }
        })
        .catch(() => {});
    };
    loadQueue().then(
      () => {
        // Rows fetched before the queue was read lack its edits (overlay.ts).
        void qc.invalidateQueries({ queryKey: queryKeys.tasksAll });
        void qc.invalidateQueries({
          predicate: ({ queryKey }) => queryKey[0] === "task" && queryKey.length === 2,
        });
        flush();
      },
      () => {
        toast.error("Could not read the changes saved on this device");
      },
    );
    // Without this the browser may drop the queue under storage pressure.
    void navigator.storage?.persist?.().catch(() => {});
    const onVisible = () => {
      if (document.visibilityState === "visible") flush();
    };
    window.addEventListener("online", flush);
    document.addEventListener("visibilitychange", onVisible);
    return () => {
      window.removeEventListener("online", flush);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [qc]);

  useEffect(() => {
    if (waiting === 0) return;
    const flush = () => void flushQueue(qc).catch(() => {});
    if (online) flush();
    const timer = setInterval(flush, retryMs);
    return () => clearInterval(timer);
  }, [qc, online, waiting]);
}
