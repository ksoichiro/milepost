import { afterEach, expect, test, vi } from "vitest";
import { getFontStatus, resetFontStatus, setFontStatus, subscribeFontStatus } from "./fontStatus";

afterEach(() => {
  resetFontStatus();
});

test("statusStartsIdleAndNotifiesOnChange", () => {
  const listener = vi.fn();
  const unsubscribe = subscribeFontStatus(listener);
  expect(getFontStatus("sans")).toBe("idle");

  setFontStatus("sans", "loading");
  expect(getFontStatus("sans")).toBe("loading");
  expect(listener).toHaveBeenCalledTimes(1);

  setFontStatus("sans", "loading");
  expect(listener).toHaveBeenCalledTimes(1);

  unsubscribe();
  setFontStatus("sans", "loaded");
  expect(listener).toHaveBeenCalledTimes(1);
});

test("slotsAreIndependent", () => {
  setFontStatus("mono", "error");
  expect(getFontStatus("mono")).toBe("error");
  expect(getFontStatus("sans")).toBe("idle");
});
