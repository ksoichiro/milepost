import * as Popover from "@radix-ui/react-popover";
import { Gauge } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { useRefreshAgentRateLimit } from "../../api/mutations";
import { useAgentRateLimit } from "../../api/queries";
import { type Level, planLevel, planMeter } from "../agent/usage";
import styles from "./UsageButton.module.css";

type Backend = "claude" | "codex";

const backends: { id: Backend; label: string }[] = [
  { id: "claude", label: "Claude Code" },
  { id: "codex", label: "Codex" },
];

function useNow(): Date {
  const [now, setNow] = useState(() => new Date());
  useEffect(() => {
    const id = setInterval(() => setNow(new Date()), 60_000);
    return () => clearInterval(id);
  }, []);
  return now;
}

function Row({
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
  return (
    <div className={styles.row} data-level={level}>
      <span className={styles.rowLabel}>{label}</span>
      <span className={styles.track} aria-hidden>
        <span className={styles.fill} style={{ width: `${Math.min(percent ?? 0, 100)}%` }} />
      </span>
      <span className={styles.percent}>{percent === null ? "—" : `${percent}%`}</span>
      <span className={styles.detail}>{detail.replace("\n", " · ")}</span>
    </div>
  );
}

function BackendUsage({
  backend,
  label,
  error,
}: {
  backend: Backend;
  label: string;
  error: string | null;
}) {
  const now = useNow();
  const limit = useAgentRateLimit(backend);
  const data = limit.data;
  const five = planMeter(data?.five_hour, data?.received_at, now);
  const seven = planMeter(data?.seven_day, data?.received_at, now);
  return (
    <section className={styles.backend} aria-label={label}>
      <h3 className={styles.heading}>{label}</h3>
      <Row
        label="5h"
        percent={five.percent}
        level={five.percent === null ? "ok" : planLevel(five.percent)}
        detail={five.detail}
      />
      <Row
        label="7d"
        percent={seven.percent}
        level={seven.percent === null ? "ok" : planLevel(seven.percent)}
        detail={seven.detail}
      />
      {error !== null && (
        <span className={styles.error} role="alert">
          {error}
        </span>
      )}
    </section>
  );
}

// Mounted only while the popover is open, so the usage is fetched when the owner
// looks at it and not on every screen.
function Panel() {
  const claude = useRefreshAgentRateLimit("claude");
  const codex = useRefreshAgentRateLimit("codex");
  const mutations = { claude, codex };
  const pending = claude.isPending || codex.isPending;
  const refresh = () => {
    claude.mutate();
    codex.mutate();
  };
  return (
    <>
      {backends.map((b) => (
        <BackendUsage
          key={b.id}
          backend={b.id}
          label={b.label}
          error={mutations[b.id].error?.message ?? null}
        />
      ))}
      <div className={styles.actions}>
        <button type="button" className={styles.refresh} disabled={pending} onClick={refresh}>
          {pending ? "Refreshing…" : "Refresh"}
        </button>
        <span className={styles.note}>
          Refresh asks each CLI for its current usage. Claude spends a little of it.
        </span>
      </div>
    </>
  );
}

// A button that opens the plan usage of Claude and Codex from any screen. The
// caller styles the trigger so it fits the rail or the top bar.
export function UsageButton({
  className,
  children,
  align = "end",
  side = "bottom",
}: {
  className?: string;
  children?: ReactNode;
  align?: "start" | "end";
  side?: "top" | "bottom" | "right";
}) {
  return (
    <Popover.Root>
      <Popover.Trigger className={className} aria-label="Usage" title="Usage">
        <Gauge size={children ? 16 : 18} aria-hidden />
        {children}
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          className={styles.popover}
          align={align}
          side={side}
          sideOffset={6}
          collisionPadding={8}
        >
          <Panel />
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
