import { useEffect, useState } from "react";
import { useCancelAgentResume } from "../../api/mutations";
import { useRunners, useSettings } from "../../api/queries";
import type { AgentSession } from "../../api/types";
import { formatResumeTime, formatUntil } from "../../lib/resumeTime";
import { isFull, runnerSlots } from "../runners/capacity";
import { runnerLabel } from "../runners/runnerText";
import styles from "./ResumeCard.module.css";

// A minute is the finest the text shows, so a finer tick would only re-render.
function useNow(initial?: Date): Date {
  const [now, setNow] = useState(() => initial ?? new Date());
  useEffect(() => {
    if (initial !== undefined) return;
    const timer = setInterval(() => setNow(new Date()), 60_000);
    return () => clearInterval(timer);
  }, [initial]);
  return initial ?? now;
}

export function ResumeCard({ session, now: fixedNow }: { session: AgentSession; now?: Date }) {
  const now = useNow(fixedNow);
  const cancel = useCancelAgentResume(session.id);
  const status = useSettings().data?.agent_auto_start_status;
  const at = new Date(session.resume_at ?? Number.NaN);
  const waiting = at.getTime() <= now.getTime();
  const slots = runnerSlots(useRunners(waiting).data, session.runner ?? "");
  if (session.resume_at == null) return null;
  const signIn = session.resume_kind === "sign_in";
  return (
    <div className={styles.card} role="group" aria-label={signIn ? "Not signed in" : "Usage limit"}>
      <div className={styles.title}>{signIn ? "Not signed in" : "Usage limit reached"}</div>
      {waiting ? (
        <div>
          {isFull(slots)
            ? `Waiting for a free slot on ${runnerLabel(slots.name)} (${slots.working} of ${slots.max} working).`
            : status
              ? `Waiting for a free slot (${status.working} of ${status.max_working} working).`
              : "Waiting for a free slot."}
        </div>
      ) : (
        <div>
          {signIn ? "Retries automatically at" : "Resumes automatically at"}{" "}
          {formatResumeTime(at, now)} (in {formatUntil(at, now)}).
        </div>
      )}
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.button}
          disabled={cancel.isPending}
          onClick={() => cancel.mutate()}
        >
          Cancel auto-resume
        </button>
      </div>
    </div>
  );
}
