import { expect, test } from "vitest";
import { formatDateTime } from "./dateTime";

test("formatsMonthDayAndClockWithoutLocale", () => {
  expect(formatDateTime(new Date(2026, 10, 3, 23, 36))).toBe("11/3 23:36");
});

test("padsHourAndMinuteOnly", () => {
  expect(formatDateTime(new Date(2026, 0, 2, 0, 5))).toBe("1/2 00:05");
});
