import { renderHook } from "@testing-library/react";
import { afterEach, beforeEach, expect, test } from "vitest";
import { usePageZoomLock } from "./pageZoomLock";

const original = "width=device-width, initial-scale=1.0, viewport-fit=cover";
let meta: HTMLMetaElement;

beforeEach(() => {
  meta = document.createElement("meta");
  meta.name = "viewport";
  meta.content = original;
  document.head.append(meta);
});

afterEach(() => meta.remove());

test("caps the page scale while active and restores the tag after", () => {
  const { rerender, unmount } = renderHook(({ active }) => usePageZoomLock(active), {
    initialProps: { active: false },
  });
  expect(meta.content).toBe(original);

  rerender({ active: true });
  expect(meta.content).toBe(`${original}, maximum-scale=1, user-scalable=no`);

  rerender({ active: false });
  expect(meta.content).toBe(original);

  rerender({ active: true });
  unmount();
  expect(meta.content).toBe(original);
});

test("does nothing without a viewport tag", () => {
  meta.remove();
  const { unmount } = renderHook(() => usePageZoomLock(true));
  unmount();
  expect(document.querySelector('meta[name="viewport"]')).toBeNull();
});
