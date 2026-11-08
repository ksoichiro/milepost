import { expect, test } from "vitest";
import { sideOfPointer } from "./side";

const over = { rect: { top: 100, height: 40 } };

test("sideOfPointerComparesTheLatestPointerYWithTheRect", () => {
  // The rect's center is 120.
  expect(sideOfPointer({ over }, 119)).toBe("before");
  expect(sideOfPointer({ over }, 120)).toBe("after");
  expect(sideOfPointer({ over }, -500)).toBe("before");
});

test("sideOfPointerIsNullWithoutAPosition", () => {
  expect(sideOfPointer({ over }, null)).toBeNull();
  expect(sideOfPointer({ over: null }, 50)).toBeNull();
});
