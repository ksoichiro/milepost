import * as Popover from "@radix-ui/react-popover";
import { Gauge } from "lucide-react";
import { useEffect, useState, type ReactNode } from "react";
import { type UsageTarget, useRefreshAgentRateLimits } from "../../api/mutations";
import { useAgentRateLimit, useRunners, useSettings, useUsageRunner } from "../../api/queries";
import type { Runner } from "../../api/types";
import { type Level, planLevel, planMeter } from "../agent/usage";
import { LOCAL_RUNNER, runnerLabel, runnerStatusText } from "../runners/runnerText";
import styles from "./UsageButton.module.css";

type Backend = "claude" | "codex";

const backends: { id: Backend; label: string; short: string }[] = [
  { id: "claude", label: "Claude Code", short: "Claude" },
  { id: "codex", label: "Codex", short: "Codex" },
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
  runnerId,
  backend,
  label,
  error,
  nested = false,
}: {
  runnerId: string;
  backend: Backend;
  label: string;
  // Under the name of a runner, which is the heading above.
  nested?: boolean;
  error: string | null;
}) {
  const Heading = nested ? "h4" : "h3";
  const now = useNow();
  const limit = useAgentRateLimit(backend, runnerId);
  const data = limit.data;
  const five = planMeter(data?.five_hour, data?.received_at, now);
  const seven = planMeter(data?.seven_day, data?.received_at, now);
  return (
    <section className={styles.backend} aria-label={label}>
      <Heading className={styles.heading}>{label}</Heading>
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

function asBackend(value: string | null | undefined): Backend | null {
  return value === "claude" || value === "codex" ? value : null;
}

// The backend the next auto start would use, so the badge shows the usage of
// the one that matters now (it follows a fallback). Without one, the default
// backend setting applies, and Claude Code when that is unset too.
function useNextBackend(): Backend {
  const settings = useSettings().data;
  return (
    asBackend(settings?.agent_auto_start_status?.backend) ??
    asBackend(settings?.agent_backend) ??
    asBackend(settings?.agent_backend_default) ??
    "claude"
  );
}

function clock(d: Date): string {
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

// One row per backend: name, bar, the 5h percent and its reset time. The 7d window stays
// in the popover, to keep the rail item short.
function GlanceBackend({
  runnerId,
  backend,
  label,
}: {
  runnerId: string;
  backend: Backend;
  label: string;
}) {
  const now = useNow();
  const data = useAgentRateLimit(backend, runnerId).data;
  const five = planMeter(data?.five_hour, data?.received_at, now);
  const percent = five.percent;
  // planMeter returns a null percent for a window already past its reset, so a
  // time is shown only for a live window. A 5h window ends within five hours,
  // so the clock time alone is clear and keeps the narrow rail on one line.
  const resets = percent === null || !data?.five_hour ? null : new Date(data.five_hour.resets_at);
  return (
    <span className={styles.glanceRow} data-level={percent === null ? "ok" : planLevel(percent)}>
      <span className={styles.glanceName}>{label}</span>
      <span className={styles.track} aria-hidden>
        <span className={styles.fill} style={{ width: `${Math.min(percent ?? 0, 100)}%` }} />
      </span>
      <span className={styles.percent}>{percent === null ? "—" : `${percent}%`}</span>
      <span className={styles.resetAt} title={resets === null ? undefined : "Resets"}>
        {resets === null ? "" : clock(resets)}
      </span>
    </span>
  );
}

// Always visible, fed by the values the server has already recorded: reading
// them never runs a CLI. Only the Refresh button in the popover does that.
// The full rail shows both backends; the icon rail and the top bar show a
// badge with the 5h value of the next backend. Which one is visible is a
// matter of the caller's CSS (see Rail.module.css), so both are rendered.
function Glance({ full }: { full: boolean }) {
  const next = useNextBackend();
  const now = useNow();
  const runner = useUsageRunner();
  // Names the machine only when it is not the obvious one.
  const on = runner.name === LOCAL_RUNNER ? "" : ` on ${runner.name}`;
  const data = useAgentRateLimit(next, runner.id).data;
  const five = planMeter(data?.five_hour, data?.received_at, now);
  const level = five.percent === null ? "ok" : planLevel(five.percent);
  return (
    <>
      {full && (
        <span
          className={styles.glance}
          data-usage-glance
          data-testid="usage-glance"
          title={`5h${on}`}
        >
          {backends.map((b) => (
            <GlanceBackend key={b.id} runnerId={runner.id} backend={b.id} label={b.short} />
          ))}
        </span>
      )}
      <span
        className={styles.badge}
        data-usage-badge
        data-level={level}
        data-testid="usage-badge"
        title={`${backends.find((b) => b.id === next)?.label} 5h${on}`}
      >
        {five.percent === null ? "—" : five.percent}
      </span>
    </>
  );
}

const targetKey = ({ runnerId, backend }: UsageTarget) => `${runnerId}/${backend}`;

function hasTool(runner: Runner, backend: Backend): boolean {
  return runner.capabilities.tools?.[backend]?.found === true;
}

// One runner of several: its name, its state while it is not online, and the
// backends it has.
function RunnerUsage({ runner, errors }: { runner: Runner; errors: Record<string, string> }) {
  const label = runnerLabel(runner.name);
  const missing = backends.filter((b) => !hasTool(runner, b.id));
  return (
    <section className={styles.runner} aria-label={label}>
      <h3 className={styles.runnerName}>
        {label}
        {runner.status !== "online" && (
          <span className={styles.runnerStatus}>{runnerStatusText(runner)}</span>
        )}
      </h3>
      {backends
        .filter((b) => hasTool(runner, b.id))
        .map((b) => (
          <BackendUsage
            key={b.id}
            runnerId={runner.id}
            backend={b.id}
            label={b.label}
            error={errors[targetKey({ runnerId: runner.id, backend: b.id })] ?? null}
            nested
          />
        ))}
      {missing.length > 0 && (
        <span className={styles.note}>
          {missing.map((b) => b.label).join(" and ")} not found on this machine
        </span>
      )}
    </section>
  );
}

// Mounted only while the popover is open: the details (Resets, Updated) and
// Refresh are not needed on every screen.
function Panel() {
  const runners = useRunners();
  const [errors, setErrors] = useState<Record<string, string>>({});
  const refresh = useRefreshAgentRateLimits((target, reason) =>
    setErrors((old) => ({ ...old, [targetKey(target)]: reason })),
  );
  // With this server alone nothing is named, and its CLIs are asked whatever
  // was detected, so that the reason of a missing one shows.
  const several = (runners.data ?? []).some((runner) => runner.id !== LOCAL_RUNNER)
    ? (runners.data ?? [])
    : null;
  const targets: UsageTarget[] =
    several === null
      ? backends.map((b) => ({ runnerId: LOCAL_RUNNER, backend: b.id }))
      : several
          .filter((runner) => runner.status === "online")
          .flatMap((runner) =>
            backends
              .filter((b) => hasTool(runner, b.id))
              .map((b) => ({ runnerId: runner.id, backend: b.id })),
          );
  if (runners.isPending) return <span className={styles.note}>Loading…</span>;
  return (
    <>
      {several === null
        ? backends.map((b) => (
            <BackendUsage
              key={b.id}
              runnerId={LOCAL_RUNNER}
              backend={b.id}
              label={b.label}
              error={errors[targetKey({ runnerId: LOCAL_RUNNER, backend: b.id })] ?? null}
            />
          ))
        : several.map((runner) => <RunnerUsage key={runner.id} runner={runner} errors={errors} />)}
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.refresh}
          disabled={refresh.isPending || targets.length === 0}
          onClick={() => {
            setErrors({});
            refresh.mutate(targets);
          }}
        >
          {refresh.isPending ? "Refreshing…" : "Refresh"}
        </button>
        <span className={styles.note}>
          Refresh asks each CLI for its current usage. Claude spends a little of it.
          {several !== null && " Runners that are not online keep their last value."}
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
      <Popover.Trigger
        className={[styles.trigger, className].filter(Boolean).join(" ")}
        aria-label="Usage"
        title="Usage"
      >
        <Gauge size={children ? 16 : 18} aria-hidden />
        {children}
        <Glance full={Boolean(children)} />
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
