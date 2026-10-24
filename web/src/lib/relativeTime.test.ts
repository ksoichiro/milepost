import { expect, test } from "vitest";
import { relativeTime } from "./relativeTime";

const now = new Date("2026-10-24T12:00:00Z");

test.each([
  ["2026-10-24T11:59:40Z", "just now"],
  ["2026-10-24T11:55:00Z", "5m ago"],
  ["2026-10-24T09:00:00Z", "3h ago"],
  ["2026-10-22T12:00:00Z", "2d ago"],
  ["2026-08-24T12:00:00Z", "2026-08-24"],
  ["2026-10-24T12:05:00Z", "just now"],
])("%s is %s", (iso, expected) => {
  expect(relativeTime(iso, now)).toBe(expected);
});
