import { expect, test } from "vitest";
import { sideOfPointer } from "./side";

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
