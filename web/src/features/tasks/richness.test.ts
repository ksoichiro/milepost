import { expect, test } from "vitest";
import { richness } from "./richness";

test.each([
  ["0", "", 0],
  ["1", "a", 1],
  ["79", "a".repeat(79), 1],
  ["80", "a".repeat(80), 2],
  ["399", "a".repeat(399), 2],
  ["400", "a".repeat(400), 3],
] as const)("%s characters", (_name, body, level) => {
  expect(richness(body)).toBe(level);
});

test("whitespace-only body", () => {
  expect(richness("  \n\t  ")).toBe(0);
  // Surrounding whitespace does not count toward the thresholds either.
  expect(richness(`   ${"a".repeat(79)}   `)).toBe(1);
});

test("missing body", () => {
  expect(richness(null)).toBe(0);
  expect(richness(undefined)).toBe(0);
});
