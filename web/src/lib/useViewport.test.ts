import { renderHook } from "@testing-library/react";
import { expect, test } from "vitest";
import { mockViewport } from "../test/viewport";
import { useViewport } from "./useViewport";

test("withoutMatchMediaIsDesktop", () => {
  expect(renderHook(() => useViewport()).result.current).toBe("desktop");
});

test.each([
  [390, "phone"],
  [767, "phone"],
  [768, "tablet"],
  [820, "tablet"],
  [1023, "tablet"],
  [1024, "desktop"],
  [1440, "desktop"],
] as const)("width %i is %s", (width, expected) => {
  mockViewport(width);
  expect(renderHook(() => useViewport()).result.current).toBe(expected);
});

test("followsChangeEvents", () => {
  mockViewport(1280);
  const { result } = renderHook(() => useViewport());
  expect(result.current).toBe("desktop");

  mockViewport(820);
  expect(result.current).toBe("tablet");

  mockViewport(390);
  expect(result.current).toBe("phone");
});
