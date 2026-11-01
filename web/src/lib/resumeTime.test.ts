import { expect, test } from "vitest";
import { formatResumeTime, formatUntil } from "./resumeTime";

const now = new Date(2026, 10, 1, 13, 21);

test("todayShowsOnlyTheClock", () => {
  expect(formatResumeTime(new Date(2026, 10, 1, 15, 3), now)).toBe("15:03");
});

test("exactlyNowIsToday", () => {
  expect(formatResumeTime(now, now)).toBe("13:21");
});

test("nextDayShowsTheDate", () => {
  expect(formatResumeTime(new Date(2026, 10, 3, 15, 3), now)).toBe("11/3 15:03");
  expect(formatResumeTime(new Date(2026, 10, 2, 0, 5), now)).toBe("11/2 00:05");
});

test("untilFormats", () => {
  expect(formatUntil(new Date(2026, 10, 1, 15, 3), now)).toBe("1 h 42 min");
  expect(formatUntil(new Date(2026, 10, 1, 14, 3), now)).toBe("42 min");
  expect(formatUntil(new Date(2026, 10, 1, 15, 21), now)).toBe("2 h");
  expect(formatUntil(new Date(2026, 10, 1, 13, 21, 30), now)).toBe("less than a minute");
  expect(formatUntil(now, now)).toBe("less than a minute");
});
