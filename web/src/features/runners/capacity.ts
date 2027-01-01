import type { Runner } from "../../api/types";
import { LOCAL_RUNNER } from "./runnerText";

// The task sessions of a runner and its limit. Only a runner with a limit has
// one of these, so undefined means that there is always room.
export type RunnerSlots = { name: string; working: number; max: number };

export function runnerSlots(
  runners: ReadonlyArray<Runner> | undefined,
  name: string,
): RunnerSlots | undefined {
  const runner = runners?.find((entry) => entry.name === (name || LOCAL_RUNNER));
  if (runner === undefined || runner.max_sessions === 0) return undefined;
  return { name: runner.name, working: runner.working_sessions, max: runner.max_sessions };
}

export function isFull(slots: RunnerSlots | undefined): slots is RunnerSlots {
  return slots !== undefined && slots.working >= slots.max;
}

const gib = 1024 ** 3;

// One digit after the point is enough to see a machine fill up.
function gigabytes(bytes: number): string {
  return String(Math.round((bytes / gib) * 10) / 10);
}

export type LoadMeter = { text: string; percent: number };

// What could be read. A machine may report one and not the other.
export function loadMeters(load: Runner["load"]): LoadMeter[] {
  const meters: LoadMeter[] = [];
  if (load?.cpu_percent !== undefined) {
    meters.push({ text: `CPU ${load.cpu_percent}%`, percent: load.cpu_percent });
  }
  if (load?.memory_total !== undefined && load.memory_total > 0) {
    const used = load.memory_used ?? 0;
    meters.push({
      text: `Memory ${gigabytes(used)} of ${gigabytes(load.memory_total)} GB`,
      percent: Math.round((used / load.memory_total) * 100),
    });
  }
  return meters;
}

export function workingText(runner: Pick<Runner, "working_sessions" | "max_sessions">): string {
  const { working_sessions: working, max_sessions: max } = runner;
  if (max > 0) return `${working} of ${max} agents working`;
  return working === 1 ? "1 agent working" : `${working} agents working`;
}
