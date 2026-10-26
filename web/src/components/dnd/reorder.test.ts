import { expect, test } from "vitest";
import { blockKeysWhileDragging, planReorder } from "./reorder";

const ids = ["a", "b", "c"];

test("planReorderBeforeAndAfter", () => {
  expect(planReorder("a", "c", "before", ids)).toEqual({ before: "c" });
  expect(planReorder("a", "b", "after", ids)).toEqual({ after: "b" });
  expect(planReorder("c", "a", "before", ids)).toEqual({ before: "a" });
  expect(planReorder("c", "b", "before", ids)).toEqual({ before: "b" });
});

test("planReorderSelfIsNull", () => {
  expect(planReorder("a", "a", "before", ids)).toBeNull();
});

test("planReorderOntoTheSameSlotIsNull", () => {
  // After the row above, or before the row below, is where it already sits.
  expect(planReorder("b", "a", "after", ids)).toBeNull();
  expect(planReorder("b", "c", "before", ids)).toBeNull();
});

test("keyGuardStopsKeysButLetsEscapeReachDndKit", () => {
  const seen: string[] = [];
  const onDocument = (event: KeyboardEvent) => seen.push(`${event.key}:${event.defaultPrevented}`);
  document.addEventListener("keydown", onDocument);
  document.addEventListener("keydown", blockKeysWhileDragging, true);
  try {
    for (const key of ["Escape", "j"]) {
      document.body.dispatchEvent(
        new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }),
      );
    }
  } finally {
    document.removeEventListener("keydown", blockKeysWhileDragging, true);
    document.removeEventListener("keydown", onDocument);
  }
  // dnd-kit listens on the document in the bubble phase: Escape must still
  // get there to cancel the drag, already marked as handled.
  expect(seen).toEqual(["Escape:true"]);
});
