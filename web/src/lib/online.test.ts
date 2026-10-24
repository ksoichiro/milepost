import { act, renderHook } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { isOnline, markNetworkError, markNetworkOk, useOnline } from "./online";

afterEach(() => {
  markNetworkOk();
  vi.restoreAllMocks();
});

function stubOnLine(value: boolean) {
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(value);
}

test("offlineEventFlipsState", () => {
  const { result } = renderHook(() => useOnline());
  expect(result.current).toBe(true);

  act(() => {
    stubOnLine(false);
    window.dispatchEvent(new Event("offline"));
  });
  expect(result.current).toBe(false);
  expect(isOnline()).toBe(false);

  act(() => {
    stubOnLine(true);
    window.dispatchEvent(new Event("online"));
  });
  expect(result.current).toBe(true);
});

test("networkErrorMarksOfflineUntilNextSuccess", () => {
  const { result } = renderHook(() => useOnline());
  expect(result.current).toBe(true);

  act(() => markNetworkError());
  expect(result.current).toBe(false);
  expect(isOnline()).toBe(false);

  act(() => markNetworkOk());
  expect(result.current).toBe(true);
  expect(isOnline()).toBe(true);
});
