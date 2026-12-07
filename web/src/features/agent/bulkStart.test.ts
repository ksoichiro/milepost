import { expect, test } from "vitest";
import type { StatusCategory } from "../../api/types";
import { failedMessage, freeSlots, leftOutMessage, planBulkStart } from "./bulkStart";

const task = (display_id: string, status_category: StatusCategory = "todo") => ({
  display_id,
  status_category,
});

test("freeSlotsIsTheLimitMinusTheWorkingSessionsAndNeverNegative", () => {
  expect(freeSlots({ working: 1, max_working: 3 })).toBe(2);
  expect(freeSlots({ working: 4, max_working: 3 })).toBe(0);
  // Unknown until the settings arrive: nothing may start on a guess.
  expect(freeSlots(undefined)).toBe(0);
});

test("planStartsTheFirstTasksOfTheListAndLeavesTheRest", () => {
  const plan = planBulkStart([task("A-1"), task("A-2"), task("A-3")], 2);
  expect(plan.start.map((item) => item.display_id)).toEqual(["A-1", "A-2"]);
  expect(plan.left.map((item) => item.display_id)).toEqual(["A-3"]);
});

test("planWithRoomForAllLeavesNone", () => {
  const plan = planBulkStart([task("A-1"), task("A-2")], 5);
  expect(plan.start).toHaveLength(2);
  expect(plan.left).toEqual([]);
});

test("planWithNoFreeSlotStartsNone", () => {
  const plan = planBulkStart([task("A-1"), task("A-2")], 0);
  expect(plan.start).toEqual([]);
  expect(plan.left).toHaveLength(2);
});

test("planCountsOnlyTheWaitingTasksItStarts", () => {
  const plan = planBulkStart([task("A-1", "waiting"), task("A-2"), task("A-3", "waiting")], 2);
  expect(plan.waiting).toBe(1);
});

test("messagesNameTheTasks", () => {
  expect(failedMessage(["A-1 (conflict)", "A-2 (boom)"], 3)).toBe(
    "Could not start 2 of 3 tasks: A-1 (conflict), A-2 (boom)",
  );
  expect(leftOutMessage(["A-3", "A-4"])).toBe("Not started, no free slot: A-3, A-4");
});
