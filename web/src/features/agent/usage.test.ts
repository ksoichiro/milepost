import { describe, expect, it } from "vitest";
import { contextLevel, contextUsage, planLevel, planMeter } from "./usage";
import { ev } from "./timeline.fixtures";

const assistant = (
  seq: number,
  usage: unknown,
  parent: string | null = null,
  model = "claude-haiku-5-5",
) =>
  ev(seq, "claude", "assistant", {
    type: "assistant",
    message: { model, usage },
    parent_tool_use_id: parent,
  });

const result = (seq: number, modelUsage?: unknown) =>
  ev(seq, "claude", "result/success", { type: "result", ...(modelUsage ? { modelUsage } : {}) });

const usage = { input_tokens: 2, cache_creation_input_tokens: 209, cache_read_input_tokens: 39224 };

describe("contextUsage", () => {
  it("sums input tokens of the last top-level assistant and reads the window", () => {
    const events = [
      assistant(1, usage),
      result(2, { "claude-haiku-5-5": { contextWindow: 1000000 } }),
    ];
    expect(contextUsage(events)).toEqual({ tokens: 39435, window: 1000000, percent: 4 });
  });

  it("ignores sub-agent assistants", () => {
    const events = [
      assistant(1, usage),
      assistant(2, { input_tokens: 900000 }, "toolu_1"),
      result(3, { "claude-haiku-5-5": { contextWindow: 1000000 } }),
    ];
    expect(contextUsage(events).tokens).toBe(39435);
  });

  it("is all null without an assistant", () => {
    expect(contextUsage([])).toEqual({ tokens: null, window: null, percent: null });
  });

  it("has no window or percent without a result", () => {
    expect(contextUsage([assistant(1, usage)])).toEqual({
      tokens: 39435,
      window: null,
      percent: null,
    });
  });

  it("falls back to an earlier result when the newest has no modelUsage", () => {
    const events = [
      assistant(1, usage),
      result(2, { "claude-haiku-5-5": { contextWindow: 200000 } }),
      result(3),
    ];
    expect(contextUsage(events).window).toBe(200000);
  });

  it("uses the largest window when the model key does not match", () => {
    const events = [
      assistant(1, usage),
      result(2, { a: { contextWindow: 200000 }, b: { contextWindow: 1000000 } }),
    ];
    expect(contextUsage(events).window).toBe(1000000);
  });

  it("calculates context from Codex's translated token usage", () => {
    const events = [
      assistant(
        1,
        { input_tokens: 50000, cache_creation_input_tokens: 3949, cache_read_input_tokens: 70000 },
        null,
        "gpt-x",
      ),
      result(2, { "gpt-x": { contextWindow: 200000 } }),
    ];
    expect(contextUsage(events)).toEqual({ tokens: 123949, window: 200000, percent: 62 });
  });
});

describe("levels", () => {
  it("contextLevel thresholds are 70 and 80", () => {
    expect(contextLevel(69)).toBe("ok");
    expect(contextLevel(70)).toBe("warn");
    expect(contextLevel(80)).toBe("danger");
  });
  it("planLevel thresholds are 80 and 90", () => {
    expect(planLevel(79)).toBe("ok");
    expect(planLevel(80)).toBe("warn");
    expect(planLevel(90)).toBe("danger");
  });
});

describe("planMeter", () => {
  const now = new Date(2026, 10, 1, 13, 0);
  const resetsAt = new Date(2026, 10, 1, 14, 0).toISOString();

  it("shows percent and reset time", () => {
    const m = planMeter({ resets_at: resetsAt, status: "allowed", utilization: 0.92 }, null, now);
    expect(m.percent).toBe(92);
    expect(m.detail).toContain("Resets 14:00");
  });

  it("uses weekday and H:MM when the reset is not today", () => {
    const later = new Date(2026, 10, 3, 9, 5).toISOString();
    const m = planMeter({ resets_at: later, status: "allowed", utilization: 0.5 }, null, now);
    expect(m.detail).toContain("Resets Tue 9:05");
  });

  it("is null after the reset time", () => {
    const past = new Date(2026, 10, 1, 12, 0).toISOString();
    const m = planMeter({ resets_at: past, status: "allowed", utilization: 0.9 }, null, now);
    expect(m.percent).toBeNull();
    expect(m.detail).toBe("Reset at 12:00, no newer value yet");
  });

  it("is null without a window", () => {
    expect(planMeter(null, null, now)).toEqual({ percent: null, detail: "No usage reported yet" });
  });

  it("adds how long ago the value arrived", () => {
    const received = new Date(2026, 10, 1, 12, 48).toISOString();
    const m = planMeter(
      { resets_at: resetsAt, status: "allowed", utilization: 0.1 },
      received,
      now,
    );
    expect(m.detail).toBe("Resets 14:00\nUpdated 12 min ago");
    const fresh = new Date(2026, 10, 1, 12, 59, 30).toISOString();
    expect(
      planMeter({ resets_at: resetsAt, status: "allowed", utilization: 0.1 }, fresh, now).detail,
    ).toContain("Updated just now");
  });
});
