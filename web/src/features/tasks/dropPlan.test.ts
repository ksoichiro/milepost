import { expect, test } from "vitest";
import type { Milestone, Task } from "../../api/types";
import {
  milestones as fixtureMilestones,
  statuses,
  tasks as fixtureTasks,
} from "../../test/handlers";
import { groupTasks, type Group, type GroupMode } from "./grouping";
import { groupPatch, planDrop, sideOf, type DropTarget } from "./dropPlan";

function fixture(id: string, fields: Partial<Task> = {}): Task {
  const found = fixtureTasks.find((task) => task.display_id === id);
  if (!found) throw new Error(`no fixture task ${id}`);
  return { ...structuredClone(found), ...fields };
}

// MOD-3 is P2 so that P2 holds two rows: MOD-2, then MOD-3 by rank.
function list(overrides: Record<string, Partial<Task>> = {}): Task[] {
  return ["MOD-1", "MOD-2", "MOD-3", "MOD-4"].map((id) =>
    fixture(id, { ...(id === "MOD-3" ? { priority: "P2" } : {}), ...overrides[id] }),
  );
}

function groupsOf(
  tasks: Task[],
  mode: GroupMode = "priority",
  milestones: Milestone[] = fixtureMilestones as Milestone[],
) {
  return groupTasks(tasks, mode, { statuses, milestones }, { showDone: true, selectedId: null });
}

function idOf(tasks: Task[], displayId: string): string {
  const found = tasks.find((task) => task.display_id === displayId);
  if (!found) throw new Error(`no task ${displayId}`);
  return found.id;
}

function row(tasks: Task[], displayId: string, side: "before" | "after"): DropTarget {
  return { kind: "row", taskId: idOf(tasks, displayId), side };
}

function header(groups: Group[], match: (group: Group) => boolean): DropTarget {
  const found = groups.find(match);
  if (!found) throw new Error("no such group");
  return { kind: "group", groupKey: found.key };
}

test("sideOfPicksBeforeAboveCenter", () => {
  const over = { top: 100, height: 40 };
  expect(sideOf({ top: 90, height: 40 }, over)).toBe("before");
  expect(sideOf({ top: 110, height: 40 }, over)).toBe("after");
  expect(sideOf({ top: 100, height: 40 }, over)).toBe("after");
});

test("sameGroupRowSendsMove", () => {
  const tasks = list();
  expect(planDrop(groupsOf(tasks), idOf(tasks, "MOD-3"), row(tasks, "MOD-2", "before"))).toEqual({
    kind: "move",
    id: "MOD-3",
    move: { before: "MOD-2" },
  });
});

test("sameSpotIsNoop", () => {
  const tasks = list();
  const groups = groupsOf(tasks);
  expect(planDrop(groups, idOf(tasks, "MOD-2"), row(tasks, "MOD-2", "after"))).toBeNull();
  expect(planDrop(groups, idOf(tasks, "MOD-2"), row(tasks, "MOD-3", "before"))).toBeNull();
  expect(planDrop(groups, idOf(tasks, "MOD-3"), row(tasks, "MOD-2", "after"))).toBeNull();
  // A real move in the other direction still goes through.
  expect(planDrop(groups, idOf(tasks, "MOD-2"), row(tasks, "MOD-3", "after"))).toEqual({
    kind: "move",
    id: "MOD-2",
    move: { after: "MOD-3" },
  });
});

test("otherGroupRowSendsPatchWithPosition", () => {
  const tasks = list();
  const groups = groupsOf(tasks);
  expect(planDrop(groups, idOf(tasks, "MOD-2"), row(tasks, "MOD-1", "before"))).toEqual({
    kind: "patch",
    id: "MOD-2",
    patch: { priority: "P0", before: "MOD-1" },
  });
  expect(planDrop(groups, idOf(tasks, "MOD-2"), row(tasks, "MOD-1", "after"))).toEqual({
    kind: "patch",
    id: "MOD-2",
    patch: { priority: "P0", after: "MOD-1" },
  });
});

test("noPriorityGroupClears", () => {
  const tasks = list({ "MOD-3": { priority: null } });
  expect(planDrop(groupsOf(tasks), idOf(tasks, "MOD-2"), row(tasks, "MOD-3", "after"))).toEqual({
    kind: "patch",
    id: "MOD-2",
    patch: { clear_priority: true, after: "MOD-3" },
  });
});

test("statusModeSendsStatusName", () => {
  const tasks = list();
  expect(
    planDrop(groupsOf(tasks, "status"), idOf(tasks, "MOD-2"), row(tasks, "MOD-1", "before")),
  ).toEqual({
    kind: "patch",
    id: "MOD-2",
    patch: { status: "In Progress", before: "MOD-1" },
  });
});

test("milestoneModeSendsNameOrClear", () => {
  const milestones = [{ id: "ms1", name: "0.2.0", rank: "a0", completed_at: null }] as Milestone[];
  const tasks = list({ "MOD-1": { milestone_id: "ms1", milestone_name: "0.2.0" } });
  const groups = groupsOf(tasks, "milestone", milestones);
  expect(planDrop(groups, idOf(tasks, "MOD-2"), row(tasks, "MOD-1", "after"))).toEqual({
    kind: "patch",
    id: "MOD-2",
    patch: { milestone: "0.2.0", after: "MOD-1" },
  });
  expect(planDrop(groups, idOf(tasks, "MOD-1"), row(tasks, "MOD-2", "before"))).toEqual({
    kind: "patch",
    id: "MOD-1",
    patch: { clear_milestone: true, before: "MOD-2" },
  });
});

test("groupPatchFollowsFieldRule", () => {
  const group = { key: "k", label: "k", tasks: [] };
  expect(groupPatch({ ...group, field: { priority: null } })).toEqual({ clear_priority: true });
  expect(groupPatch({ ...group, field: { priority: "P1" } })).toEqual({ priority: "P1" });
  expect(groupPatch({ ...group, field: { status: "Todo" } })).toEqual({ status: "Todo" });
  expect(groupPatch({ ...group, field: { milestone: null } })).toEqual({ clear_milestone: true });
});

test("headerOfOtherGroupSendsFieldOnly", () => {
  const tasks = list();
  // Status mode lists every status, so Canceled is a group even without rows.
  const groups = groupsOf(tasks, "status");
  const target = header(
    groups,
    (group) => group.field.status === "Canceled" && group.tasks.length === 0,
  );
  expect(planDrop(groups, idOf(tasks, "MOD-2"), target)).toEqual({
    kind: "patch",
    id: "MOD-2",
    patch: { status: "Canceled" },
  });
});

test("headerOfGroupWithRowsSendsBeforeFirstSameStateRow", () => {
  // P2 holds a finished MOD-5 as well. An open dragged task goes before the
  // first open row, a finished one before the first finished row.
  const finished = fixture("MOD-4", {
    priority: "P2",
    rank: "a0",
    display_id: "MOD-5",
    id: "five",
  });
  const tasks = [...list(), finished];
  const groups = groupsOf(tasks);
  expect(
    planDrop(
      groups,
      idOf(tasks, "MOD-1"),
      header(groups, (group) => group.field.priority === "P2"),
    ),
  ).toEqual({ kind: "patch", id: "MOD-1", patch: { priority: "P2", before: "MOD-2" } });
  expect(
    planDrop(
      groups,
      "five",
      header(groups, (group) => group.field.priority === "P1"),
    ),
  ).toEqual({ kind: "patch", id: "MOD-5", patch: { priority: "P1", before: "MOD-4" } });
});

test("headerOfGroupWithOnlyOtherStateRowsSendsFieldOnly", () => {
  const tasks = list();
  const groups = groupsOf(tasks);
  // P1 holds only the finished MOD-4, so an open task has no row to sit before.
  expect(
    planDrop(
      groups,
      idOf(tasks, "MOD-2"),
      header(groups, (group) => group.field.priority === "P1"),
    ),
  ).toEqual({ kind: "patch", id: "MOD-2", patch: { priority: "P1" } });
});

test("headerOfOwnGroupIsNoop", () => {
  const tasks = list();
  const groups = groupsOf(tasks);
  const own = header(groups, (group) => group.field.priority === "P2");
  expect(planDrop(groups, idOf(tasks, "MOD-2"), own)).toBeNull();
});

test("differentFinishedStateRowIsNoop", () => {
  const tasks = list({ "MOD-4": { priority: "P2" } });
  const groups = groupsOf(tasks);
  expect(planDrop(groups, idOf(tasks, "MOD-2"), row(tasks, "MOD-4", "before"))).toBeNull();
  expect(planDrop(groups, idOf(tasks, "MOD-4"), row(tasks, "MOD-2", "after"))).toBeNull();
});

test("unknownIdsAreNoop", () => {
  const tasks = list();
  const groups = groupsOf(tasks);
  expect(planDrop(groups, "nope", row(tasks, "MOD-2", "before"))).toBeNull();
  expect(planDrop(groups, idOf(tasks, "MOD-2"), { kind: "group", groupKey: "nope" })).toBeNull();
});
