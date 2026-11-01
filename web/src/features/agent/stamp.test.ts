import { expect, test } from "vitest";
import { formatStamp } from "./stamp";

// Built from local components so the tests do not depend on the time zone.
const now = new Date(2026, 10, 2, 12, 0, 0);

test("sameDayShowsTimeOnly", () => {
  expect(formatStamp(new Date(2026, 10, 2, 9, 5, 7).toISOString(), now)).toBe("09:05:07");
});

test("otherDayShowsDateAndTime", () => {
  expect(formatStamp(new Date(2026, 9, 31, 23, 59, 1).toISOString(), now)).toBe(
    "2026-10-31 23:59:01",
  );
});

test("invalidDateShowsNothing", () => {
  expect(formatStamp("nope", now)).toBe("");
});
