import { act, renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { resetFontStatus } from "./fontStatus";
import { useFontStylesheets } from "./useFontStylesheets";

const links = () => document.querySelectorAll("link[data-milepost-font]");

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
  for (const link of links()) link.remove();
  resetFontStatus();
});

test("appliesAfterTheDelayNotPerKeystroke", () => {
  const { rerender } = renderHook((urls) => useFontStylesheets(urls), {
    initialProps: { fontSansUrl: "", fontMonoUrl: "" },
  });
  for (const url of ["https://a.test/1", "https://a.test/12", "https://a.test/123"]) {
    rerender({ fontSansUrl: url, fontMonoUrl: "" });
    act(() => {
      vi.advanceTimersByTime(100);
    });
    expect(links()).toHaveLength(0);
  }
  act(() => {
    vi.advanceTimersByTime(500);
  });
  expect(links()).toHaveLength(1);
  expect(links()[0]?.getAttribute("href")).toBe("https://a.test/123");
});

test("clearingTheUrlRemovesTheLink", () => {
  const { rerender } = renderHook((urls) => useFontStylesheets(urls), {
    initialProps: { fontSansUrl: "https://a.test/1", fontMonoUrl: "" },
  });
  act(() => {
    vi.advanceTimersByTime(500);
  });
  expect(links()).toHaveLength(1);

  rerender({ fontSansUrl: "", fontMonoUrl: "" });
  act(() => {
    vi.advanceTimersByTime(500);
  });
  expect(links()).toHaveLength(0);
});

test("unmountCancelsAPendingApply", () => {
  const { unmount } = renderHook((urls) => useFontStylesheets(urls), {
    initialProps: { fontSansUrl: "https://a.test/1", fontMonoUrl: "" },
  });
  unmount();
  act(() => {
    vi.advanceTimersByTime(1000);
  });
  expect(links()).toHaveLength(0);
});
