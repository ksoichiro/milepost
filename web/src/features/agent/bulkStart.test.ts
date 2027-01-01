import { expect, test } from "vitest";
import type { StatusCategory } from "../../api/types";
import {
  failedMessage,
  freeSlots,
  leftOutMessage,
  limitNotice,
  planBulkStart,
  tightLimit,
} from "./bulkStart";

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

test("theTighterOfTheTwoLimitsCounts", () => {
  const status = { working: 1, max_working: 4 };
  expect(tightLimit(status, undefined)).toEqual({ working: 1, max: 4, free: 3 });
  const studio = { name: "studio", working: 1, max: 2 };
  expect(tightLimit(status, studio)).toEqual({ working: 1, max: 2, free: 1, runner: "studio" });
  expect(tightLimit(status, { ...studio, max: 9 }).runner).toBeUndefined();
  // Nothing may start on a guess before the settings arrive.
  expect(tightLimit(undefined, studio).free).toBe(0);
});

test("theNoticeNamesTheRunnerWhoseLimitItIs", () => {
  expect(limitNotice({ working: 2, max: 2, free: 0 }, 0, 3)).toBe(
    "No free slot: 2 of 2 agents are working. Nothing will start.",
  );
  expect(limitNotice({ working: 1, max: 2, free: 1, runner: "studio" }, 1, 3)).toMatch(
    /^1 of 3 tasks will start: the limit on studio is 2 agents working at once\./,
  );
  expect(limitNotice({ working: 1, max: 1, free: 0, runner: "local" }, 0, 3)).toMatch(
    /^No free slot on This server: 1 of 1/,
  );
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
