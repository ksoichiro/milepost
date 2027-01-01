import * as Popover from "@radix-ui/react-popover";
import { useEffect, useState } from "react";
import { useAgentRateLimit } from "../../api/queries";
import type { AgentEvent } from "../../api/types";
import { contextLevel, contextUsage, type Level, planLevel, planMeter } from "./usage";
import styles from "./UsageMeters.module.css";

// A minute ticker: a plan window that passes its reset time turns into "—"
// without waiting for the next fetch.
function useNow(): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 60_000);
    return () => clearInterval(id);
  }, []);
  return now;
}

function Meter({
  label,
  percent,
  level,
  detail,
}: {
  label: string;
  percent: number | null;
  level: Level;
  detail: string;
}) {
  const text = `${label} ${percent === null ? "—" : `${percent}%`}`;
  return (
    <Popover.Root>
      <Popover.Trigger
        className={styles.meter}
        data-level={level}
        title={detail}
        aria-label={`${text}. ${detail.replace(/\n/g, ". ")}`}
      >
        <span>{text}</span>
        <span className={styles.track} aria-hidden>
          <span className={styles.fill} style={{ width: `${Math.min(percent ?? 0, 100)}%` }} />
        </span>
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content className={styles.popover} align="end" sideOffset={4}>
          {detail}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}

function contextDetail(tokens: number | null, window: number | null): string {
  if (tokens === null) return "No usage reported yet";
  const used = tokens.toLocaleString("en-US");
  return window === null ? `${used} tokens` : `${used} / ${window.toLocaleString("en-US")} tokens`;
}

export function UsageMeters({
  events,
  backend,
  runnerId,
}: {
  events: AgentEvent[];
  backend: "claude" | "codex";
  // The runner the session is on, empty while its start waits for one.
  runnerId: string;
}) {
  const now = useNow();
  const limit = useAgentRateLimit(backend, runnerId).data;
  const ctx = contextUsage(events);
  const five = planMeter(limit?.five_hour, limit?.received_at, now);
  const seven = planMeter(limit?.seven_day, limit?.received_at, now);
  return (
    <div className={styles.meters}>
      <Meter
        label="Ctx"
        percent={ctx.percent}
        level={ctx.percent === null ? "ok" : contextLevel(ctx.percent)}
        detail={contextDetail(ctx.tokens, ctx.window)}
      />
      <Meter
        label="5h"
        percent={five.percent}
        level={five.percent === null ? "ok" : planLevel(five.percent)}
        detail={five.detail}
      />
      <Meter
        label="7d"
        percent={seven.percent}
        level={seven.percent === null ? "ok" : planLevel(seven.percent)}
        detail={seven.detail}
      />
    </div>
  );
}
