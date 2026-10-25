import { expect, test } from "vitest";
import { planReorder } from "./ReorderList";

test("planReorderBeforeAndAfter", () => {
  expect(planReorder("a", "b", "before")).toEqual({ before: "b" });
  expect(planReorder("a", "b", "after")).toEqual({ after: "b" });
});

test("planReorderSelfIsNull", () => {
  expect(planReorder("a", "a", "before")).toBeNull();
});
