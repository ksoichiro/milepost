import { expect, test } from "vitest";
import { scrollAbove, sideOfPointer } from "./side";

const over = { rect: { top: 100, height: 40 } };

function at(clientY: number, deltaY: number) {
  return { activatorEvent: { clientY } as unknown as Event, delta: { y: deltaY }, over };
}

test("sideOfPointerUsesStartPlusDelta", () => {
  expect(sideOfPointer(at(50, 60))).toBe("before");
  expect(sideOfPointer(at(50, 70))).toBe("after");
  expect(sideOfPointer(at(200, -81))).toBe("before");
});

test("sideOfPointerIsNullWithoutAPosition", () => {
  expect(sideOfPointer({ activatorEvent: null, delta: { y: 0 }, over })).toBeNull();
  expect(sideOfPointer({ ...at(50, 0), activatorEvent: {} as Event })).toBeNull();
  expect(sideOfPointer({ ...at(50, 0), over: null })).toBeNull();
});

test("sideOfPointerTakesOutTheScrollSinceStart", () => {
  // dnd-kit's delta grows with the scroll, the target rect does not.
  expect(sideOfPointer(at(50, 60 + 700), 700)).toBe("before");
  expect(sideOfPointer(at(50, 70 + 700), 700)).toBe("after");
});

test("scrollAboveSumsTheScrolledAncestors", () => {
  const outer = document.createElement("div");
  const inner = document.createElement("div");
  const leaf = document.createElement("span");
  outer.append(inner);
  inner.append(leaf);
  document.body.append(outer);
  Object.defineProperty(outer, "scrollTop", { value: 30 });
  Object.defineProperty(inner, "scrollTop", { value: 12 });

  expect(scrollAbove(leaf)).toBe(42);
  expect(scrollAbove(null)).toBe(0);
  outer.remove();
});
