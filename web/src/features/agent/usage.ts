import type { AgentEvent, RateLimitWindow } from "../../api/types";

export type Level = "ok" | "warn" | "danger";
export type ContextUsage = { tokens: number | null; window: number | null; percent: number | null };
export type PlanMeter = { percent: number | null; detail: string };

type Obj = Record<string, unknown>;

function obj(v: unknown): Obj | null {
  return v && typeof v === "object" ? (v as Obj) : null;
}

function num(v: unknown): number {
  return typeof v === "number" && Number.isFinite(v) ? v : 0;
}

// Context size is what the last top-level assistant turn sent as input. Sub-agent
// turns (parent_tool_use_id set) run in their own context and must not count.
function lastTokens(events: AgentEvent[]): number | null {
  for (const e of [...events].reverse()) {
    if (e.type !== "assistant") continue;
    const p = obj(e.payload);
    if (!p || p.parent_tool_use_id) continue;
    const u = obj(obj(p.message)?.usage);
    if (!u) continue;
    return (
      num(u.input_tokens) + num(u.cache_creation_input_tokens) + num(u.cache_read_input_tokens)
    );
  }
  return null;
}

function lastModel(events: AgentEvent[]): string | null {
  for (const e of [...events].reverse()) {
    if (e.type !== "assistant") continue;
    const p = obj(e.payload);
    if (!p || p.parent_tool_use_id) continue;
    const m = obj(p.message)?.model;
    if (typeof m === "string") return m;
  }
  return null;
}

// The newest result may lack modelUsage, so walk back to one that has it. When the
// model key does not match, take the largest window rather than guessing.
function contextWindow(events: AgentEvent[], model: string | null): number | null {
  for (const e of [...events].reverse()) {
    if (!e.type.startsWith("result")) continue;
    const mu = obj(obj(e.payload)?.modelUsage);
    if (!mu) continue;
    const windows = Object.entries(mu)
      .map(([k, v]) => [k, num(obj(v)?.contextWindow)] as const)
      .filter(([, w]) => w > 0);
    if (windows.length === 0) continue;
    const exact = windows.find(([k]) => k === model);
    if (exact) return exact[1];
    return Math.max(...windows.map(([, w]) => w));
  }
  return null;
}

export function contextUsage(events: AgentEvent[]): ContextUsage {
  const tokens = lastTokens(events);
  if (tokens === null) return { tokens: null, window: null, percent: null };
  const window = contextWindow(events, lastModel(events));
  const percent = window ? Math.round((tokens / window) * 100) : null;
  return { tokens, window, percent };
}

export function contextLevel(percent: number): Level {
  return percent >= 80 ? "danger" : percent >= 70 ? "warn" : "ok";
}

export function planLevel(percent: number): Level {
  return percent >= 90 ? "danger" : percent >= 80 ? "warn" : "ok";
}

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

function sameDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

export function resetLabel(d: Date, now: Date): string {
  if (sameDay(d, now)) return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const weekday = d.toLocaleDateString("en-US", { weekday: "short" });
  return `${weekday} ${d.getHours()}:${pad(d.getMinutes())}`;
}

// Same rule as the auto start scheduler (internal/autostart): a plan window at
// 100% whose reset is still ahead means the backend cannot take a new session.
// Returns the latest reset among the full windows, or null when under the limit.
export function limitResetsAt(
  limit: { five_hour?: RateLimitWindow | null; seven_day?: RateLimitWindow | null } | undefined,
  now: Date,
): Date | null {
  let latest: Date | null = null;
  for (const window of [limit?.five_hour, limit?.seven_day]) {
    if (!window || window.utilization < 1) continue;
    const resets = new Date(window.resets_at);
    if (resets.getTime() <= now.getTime()) continue;
    if (latest === null || resets > latest) latest = resets;
  }
  return latest;
}

export function planMeter(
  window: RateLimitWindow | null | undefined,
  receivedAt: string | null | undefined,
  now: Date,
): PlanMeter {
  if (!window) return { percent: null, detail: "No usage reported yet" };
  const resets = new Date(window.resets_at);
  if (resets.getTime() <= now.getTime()) {
    return { percent: null, detail: `Reset at ${resetLabel(resets, now)}, no newer value yet` };
  }
  let detail = `Resets ${resetLabel(resets, now)}`;
  if (receivedAt) {
    const minutes = Math.floor((now.getTime() - new Date(receivedAt).getTime()) / 60000);
    detail += `\nUpdated ${minutes < 1 ? "just now" : `${minutes} min ago`}`;
  }
  return { percent: Math.round(window.utilization * 100), detail };
}
