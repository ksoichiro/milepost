import { expect, test } from "vitest";
import type { Task } from "../../api/types";
import { tasks } from "../../test/handlers";
import { planUndo } from "./undoPatch";

function fixture(id: string, fields: Partial<Task> = {}): Task {
  const found = tasks.find((task) => task.display_id === id);
  if (!found) throw new Error(`no fixture task ${id}`);
  return { ...structuredClone(found), ...fields };
}

test("priorityChangeIsUndoneWithTheOldPriority", () => {
  const plan = planUndo(fixture("MOD-1"), { priority: "P1" });
  expect(plan?.patch).toEqual({ priority: "P0" });
  expect(plan?.message).toBe("MOD-1: priority P0 → P1");
});

test("addingPriorityToATaskWithoutOneIsUndoneByClearing", () => {
  expect(planUndo(fixture("MOD-3"), { priority: "P1" })?.patch).toEqual({ clear_priority: true });
});

test("clearingPriorityIsUndoneWithTheOldPriority", () => {
  const plan = planUndo(fixture("MOD-1"), { clear_priority: true });
  expect(plan?.patch).toEqual({ priority: "P0" });
  expect(plan?.message).toBe("MOD-1: priority P0 → none");
});

test("statusAndTypeAreUndoneByName", () => {
  const task = fixture("MOD-2");
  const plan = planUndo(task, { status: "Done", type: "Bug" });
  expect(plan?.patch).toEqual({ status: task.status_name, type: task.type_name });
});

test("milestoneIsUndoneByNameOrCleared", () => {
  const withMilestone = fixture("MOD-1", { milestone_name: "0.2.0" });
  expect(planUndo(withMilestone, { clear_milestone: true })?.patch).toEqual({
    milestone: "0.2.0",
  });
  const without = fixture("MOD-1", { milestone_name: null });
  expect(planUndo(without, { milestone: "0.2.0" })?.patch).toEqual({ clear_milestone: true });
});

test("noChangeMeansNothingToUndo", () => {
  const task = fixture("MOD-1");
  expect(planUndo(task, { priority: "P0", status: task.status_name.toLowerCase() })).toBeNull();
  expect(planUndo(task, { title: "New" })).toBeNull();
  expect(planUndo(task, { before: "MOD-2" })).toBeNull();
});

test("positionIsNotPartOfTheUndoPatch", () => {
  const plan = planUndo(fixture("MOD-1"), { priority: "P1", before: "MOD-2" });
  expect(plan?.patch).toEqual({ priority: "P0" });
});

const label = (name: string) => ({ id: name, name, color: "#000000" });

test("addingALabelIsUndoneWithTheOldLabelList", () => {
  const plan = planUndo(fixture("MOD-1", { labels: [label("bug")] }), { labels: ["bug", "docs"] });
  expect(plan?.patch).toEqual({ labels: ["bug"] });
  expect(plan?.message).toBe("MOD-1: labels bug → bug, docs");
});

test("removingTheLastLabelIsUndoneWithTheOldLabelList", () => {
  const plan = planUndo(fixture("MOD-1", { labels: [label("bug")] }), { labels: [] });
  expect(plan?.patch).toEqual({ labels: ["bug"] });
  expect(plan?.message).toBe("MOD-1: labels bug → none");
});

test("sameLabelsInAnotherOrderOrCaseHaveNothingToUndo", () => {
  const task = fixture("MOD-1", { labels: [label("bug"), label("docs")] });
  expect(planUndo(task, { labels: ["DOCS", "bug"] })).toBeNull();
});

test("settingAParentIsUndoneByClearing", () => {
  const plan = planUndo(fixture("MOD-2"), { parent: "MOD-1" });
  expect(plan?.patch).toEqual({ clear_parent: true });
  expect(plan?.message).toBe("MOD-2: parent none → MOD-1");
});

test("changingOrClearingTheParentIsUndoneWithTheOldParent", () => {
  const task = fixture("MOD-2", { parent_id: "x", parent_display_id: "MOD-1" });
  expect(planUndo(task, { parent: "MOD-3" })?.patch).toEqual({ parent: "MOD-1" });
  const cleared = planUndo(task, { clear_parent: true });
  expect(cleared?.patch).toEqual({ parent: "MOD-1" });
  expect(cleared?.message).toBe("MOD-2: parent MOD-1 → none");
});

test("theSameParentHasNothingToUndo", () => {
  const task = fixture("MOD-2", { parent_id: "x", parent_display_id: "MOD-1" });
  expect(planUndo(task, { parent: "mod-1" })).toBeNull();
  expect(planUndo(fixture("MOD-2"), { clear_parent: true })).toBeNull();
});
