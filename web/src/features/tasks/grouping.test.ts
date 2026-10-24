import { expect, test } from "vitest";
import type { Milestone, Status, Task } from "../../api/types";
import { statuses, tasks as fixtureTasks } from "../../test/handlers";
import { flatten, groupTasks, isFinished, type Group } from "./grouping";

const base = fixtureTasks[0] as Task;

function status(name: string): Status {
  const found = statuses.find((candidate) => candidate.name === name);
  if (!found) throw new Error(`no fixture status ${name}`);
  return found;
}

function task(id: string, fields: Partial<Task> & { status?: string } = {}): Task {
  const { status: statusName = "Todo", ...rest } = fields;
  const found = status(statusName);
  return {
    ...base,
    id,
    display_id: id,
    rank: "m",
    priority: null,
    status_id: found.id,
    status_name: found.name,
    status_category: found.category,
    ...rest,
  };
}

function milestone(id: string, name: string, rank: string, completed = false): Milestone {
  return {
    id,
    project_id: base.project_id,
    name,
    description: "",
    rank,
    target_date: null,
    completed_at: completed ? "2026-10-20T00:00:00Z" : null,
    open_task_count: 0,
    done_task_count: 0,
    created_at: base.created_at,
    updated_at: base.updated_at,
  };
}

const lookups = { statuses, milestones: [] as Milestone[] };
const closed = { showDone: false, selectedId: null };

const keys = (groups: Group[]) => groups.map((group) => group.key);
const labels = (groups: Group[]) => groups.map((group) => group.label);
const fields = (groups: Group[]) => groups.map((group) => group.field);
const ids = (groups: Group[]) => groups.map((group) => group.tasks.map((item) => item.id));

test("priorityOrderAndHiddenEmptyGroups", () => {
  const groups = groupTasks(
    [
      task("none", { rank: "a0" }),
      task("p2", { priority: "P2", rank: "a1" }),
      task("p0", { priority: "P0", rank: "a2" }),
    ],
    "priority",
    lookups,
    closed,
  );

  expect(keys(groups)).toEqual(["P0", "P2", "none"]);
  expect(labels(groups)).toEqual(["P0", "P2", "No priority"]);
  expect(fields(groups)).toEqual([{ priority: "P0" }, { priority: "P2" }, { priority: null }]);
  expect(ids(groups)).toEqual([["p0"], ["p2"], ["none"]]);
});

test("selectedTaskKeepsItsEmptyGroupVisible", () => {
  // The selected task was just marked done in the cache while finished tasks
  // are hidden: its row goes, but its group must not vanish under the cursor.
  const list = [
    task("p1", { priority: "P1", rank: "a0", status: "Done" }),
    task("p3", { priority: "P3", rank: "a1" }),
  ];

  const selected = groupTasks(list, "priority", lookups, { showDone: false, selectedId: "p1" });
  expect(keys(selected)).toEqual(["P1", "P3"]);
  expect(ids(selected)).toEqual([[], ["p3"]]);

  expect(keys(groupTasks(list, "priority", lookups, closed))).toEqual(["P3"]);
});

test("statusGroupsFollowRankAndShowEmpty", () => {
  // Lookups arrive in any order; the groups follow the status rank.
  const shuffled = [...statuses].reverse();
  const groups = groupTasks(
    [task("todo", { status: "Todo" }), task("doing", { status: "In Progress" })],
    "status",
    { statuses: shuffled, milestones: [] },
    { showDone: true, selectedId: null },
  );

  expect(labels(groups)).toEqual(["Backlog", "Todo", "In Progress", "Done", "Canceled"]);
  expect(keys(groups)).toEqual(statuses.map((item) => item.id));
  expect(ids(groups)).toEqual([[], ["todo"], ["doing"], [], []]);
  expect(groups[1]?.field).toEqual({ status: "Todo" });
});

test("milestoneGroupsHideCompletedUnlessShowDone", () => {
  const milestones = [
    milestone("ms2", "0.3.0", "a2"),
    milestone("ms1", "0.2.0", "a1", true),
    milestone("ms0", "0.1.0", "a0"),
  ];
  const list = [
    task("shipped", { milestone_id: "ms1", milestone_name: "0.2.0", status: "Done" }),
    task("next", { milestone_id: "ms2", milestone_name: "0.3.0" }),
    task("loose"),
  ];

  const hidden = groupTasks(list, "milestone", { statuses, milestones }, closed);
  expect(labels(hidden)).toEqual(["0.1.0", "0.3.0", "No milestone"]);
  expect(keys(hidden)).toEqual(["ms0", "ms2", "none"]);
  expect(fields(hidden)).toEqual([
    { milestone: "0.1.0" },
    { milestone: "0.3.0" },
    { milestone: null },
  ]);

  const shown = groupTasks(
    list,
    "milestone",
    { statuses, milestones },
    { showDone: true, selectedId: null },
  );
  expect(labels(shown)).toEqual(["0.1.0", "0.2.0", "0.3.0", "No milestone"]);
  expect(ids(shown)).toEqual([[], ["shipped"], ["next"], ["loose"]]);
});

test("finishedTasksSortAfterOpenWithinGroup", () => {
  const groups = groupTasks(
    [
      task("canceled", { priority: "P1", rank: "a0", status: "Canceled" }),
      task("done", { priority: "P1", rank: "a1", status: "Done" }),
      task("todo-late", { priority: "P1", rank: "a3" }),
      task("todo-early", { priority: "P1", rank: "a2", status: "Backlog" }),
    ],
    "priority",
    lookups,
    { showDone: true, selectedId: null },
  );

  expect(ids(groups)).toEqual([["todo-early", "todo-late", "canceled", "done"]]);
  expect(groups[0]?.tasks.map(isFinished)).toEqual([false, false, true, true]);
});

test("flattenPreservesGroupOrder", () => {
  const groups = groupTasks(
    [
      task("none", { rank: "a0" }),
      task("p0-b", { priority: "P0", rank: "a3" }),
      task("p3", { priority: "P3", rank: "a1" }),
      task("p0-a", { priority: "P0", rank: "a2" }),
    ],
    "priority",
    lookups,
    closed,
  );

  expect(flatten(groups).map((item) => item.id)).toEqual(["p0-a", "p0-b", "p3", "none"]);
});

test("unknownPriorityGetsATrailingGroup", () => {
  const groups = groupTasks(
    [task("p0", { priority: "P0" }), task("p9", { priority: "P9" }), task("none")],
    "priority",
    lookups,
    closed,
  );

  expect(labels(groups)).toEqual(["P0", "No priority", "P9"]);
  expect(fields(groups).at(-1)).toEqual({ priority: "P9" });
  expect(ids(groups).at(-1)).toEqual(["p9"]);
});
