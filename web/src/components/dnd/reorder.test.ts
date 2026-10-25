import { expect, test } from "vitest";
import { blockKeysWhileDragging, planReorder } from "./reorder";

test("planReorderBeforeAndAfter", () => {
  expect(planReorder("a", "b", "before")).toEqual({ before: "b" });
  expect(planReorder("a", "b", "after")).toEqual({ after: "b" });
});

test("planReorderSelfIsNull", () => {
  expect(planReorder("a", "a", "before")).toBeNull();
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
