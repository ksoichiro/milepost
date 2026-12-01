import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test, vi } from "vitest";
import type { Task } from "../../api/types";
import { statuses, tasks as fixtureTasks } from "../../test/handlers";
import { mockViewport } from "../../test/viewport";
import { groupTasks } from "./grouping";
import { TaskList } from "./TaskList";
import { taskIdText } from "../../test/taskId";

const [ore, hammer, changelog, mappings] = fixtureTasks as [Task, Task, Task, Task];

// The ore task gets a parent, a milestone and a pending refine proposal so
// every part of a row shows.
const tasks: Task[] = [
  {
    ...ore,
    refine_pending: true,
    agent_state: "your_turn",
    parent_id: "01TASKMOD9",
    parent_display_id: "MOD-9",
    milestone_id: "01MS1",
    milestone_name: "0.2.0",
  },
  hammer,
  changelog,
  mappings,
];

function renderList(
  props: {
    selectedId?: string | null;
    refining?: ReadonlyMap<string, boolean>;
    tasks?: Task[];
  } = {},
) {
  const list = props.tasks ?? tasks;
  const onSelect = vi.fn();
  const onOpen = vi.fn();
  const groups = groupTasks(
    list,
    "priority",
    { statuses, milestones: [] },
    { showDone: true, selectedId: null },
  );
  render(
    <TaskList
      prefix="MOD"
      tasks={list}
      groups={groups}
      selectedId={props.selectedId ?? null}
      refining={props.refining}
      editing={null}
      lookups={{ statuses, types: [], milestones: [] }}
      onSelect={onSelect}
      onOpen={onOpen}
      onEdit={vi.fn()}
      onPick={vi.fn()}
      onRename={vi.fn()}
      creatingIn={null}
      onAdd={vi.fn()}
      onCreate={vi.fn()}
      onCancelCreate={vi.fn()}
      onDragStart={vi.fn()}
      onDrop={vi.fn()}
    />,
  );
  return { onSelect, onOpen };
}

function row(displayId: string) {
  const found = screen
    .getAllByRole("option")
    .find((candidate) => within(candidate).queryByText(taskIdText(displayId)) !== null);
  if (!found) throw new Error(`no row for ${displayId}`);
  return found;
}

test("rendersRowsWithIdTitleChipsAndParent", () => {
  renderList();

  const groups = screen.getAllByRole("group");
  expect(groups.map((group) => group.getAttribute("aria-label"))).toEqual([
    "P0",
    "P1",
    "P2",
    "No priority",
  ]);

  const first = row("MOD-1");
  expect(within(first).getByText("Add the ore generation config")).toBeInTheDocument();
  expect(within(first).getByText("MOD-9")).toHaveAttribute("title", "Parent MOD-9");
  expect(within(first).getByText("Task")).toBeInTheDocument();
  expect(within(first).getByText("0.2.0")).toBeInTheDocument();
  // "Ore veins should be configurable per biome." is 43 characters: one segment.
  const bar = within(first).getByTitle("43 characters");
  expect(bar).toHaveAttribute("data-level", "1");
  expect(within(first).getByTitle("In Progress")).toHaveAttribute("data-category", "in_progress");

  // No parent, no milestone, no body: the optional parts are omitted.
  const second = row("MOD-2");
  expect(within(second).queryByTitle(/^Parent/)).not.toBeInTheDocument();
  expect(within(second).getAllByText("Task")).toHaveLength(1);
  expect(within(second).getByTitle("0 characters")).toHaveAttribute("data-level", "0");
  expect(within(second).getByTitle("Todo")).toHaveAttribute("data-category", "todo");
});

test("pendingRefineRowsShowMarker", () => {
  renderList();

  expect(within(row("MOD-1")).getByLabelText("Refine waiting for review")).toBeInTheDocument();
  expect(within(row("MOD-2")).queryByLabelText("Refine waiting for review")).toBeNull();
});

test("refiningRowsShowRunningOrWaitingMarker", () => {
  // The map is keyed by upper-case display ID; the value is "queued".
  renderList({
    refining: new Map([
      ["MOD-2", false],
      ["MOD-3", true],
    ]),
  });

  expect(within(row("MOD-2")).getByLabelText("Refine running")).toBeInTheDocument();
  expect(within(row("MOD-3")).getByLabelText("Refine waiting")).toBeInTheDocument();
  expect(within(row("MOD-4")).queryByLabelText(/^Refine/)).toBeNull();
});

test("pendingMarkerWinsOverRunningMarker", () => {
  renderList({ refining: new Map([["MOD-1", false]]) });

  expect(within(row("MOD-1")).getByLabelText("Refine waiting for review")).toBeInTheDocument();
  expect(within(row("MOD-1")).queryByLabelText("Refine running")).toBeNull();
});

test("failedRefineRowsShowFailureMarker", () => {
  const failed: Task[] = [
    { ...hammer, refine_failed: true },
    ...tasks.filter((t) => t.id !== hammer.id),
  ];
  renderList({ tasks: failed });

  expect(within(row("MOD-2")).getByLabelText("Refine failed")).toBeInTheDocument();
  expect(within(row("MOD-3")).queryByLabelText("Refine failed")).toBeNull();
});

test("runningMarkerWinsOverFailureMarker", () => {
  const failed: Task[] = [
    { ...hammer, refine_failed: true },
    ...tasks.filter((t) => t.id !== hammer.id),
  ];
  renderList({ tasks: failed, refining: new Map([["MOD-2", false]]) });

  expect(within(row("MOD-2")).getByLabelText("Refine running")).toBeInTheDocument();
  expect(within(row("MOD-2")).queryByLabelText("Refine failed")).toBeNull();
});

test("rowShowsAgentBadge", () => {
  renderList();
  expect(within(row("MOD-1")).getByLabelText("Your turn")).toBeInTheDocument();
  expect(within(row("MOD-2")).queryByLabelText("Your turn")).toBeNull();
});

test("finishedRowsAreMarked", () => {
  renderList();

  expect(row("MOD-4")).toHaveAttribute("data-finished");
  expect(within(row("MOD-4")).getByTitle("Done")).toHaveAttribute("data-category", "done");
  expect(row("MOD-1")).not.toHaveAttribute("data-finished");
});

test("clickSelectsAndEnterOrDoubleClickOpens", async () => {
  const user = userEvent.setup();
  const { onSelect, onOpen } = renderList({ selectedId: "01TASKMOD2" });

  expect(row("MOD-2")).toHaveAttribute("aria-selected", "true");
  expect(row("MOD-1")).toHaveAttribute("aria-selected", "false");

  await user.click(row("MOD-1"));
  expect(onSelect).toHaveBeenLastCalledWith("01TASKMOD1");
  expect(onOpen).not.toHaveBeenCalled();

  // A double click outside the title opens the row; on the title it edits.
  await user.dblClick(within(row("MOD-3")).getByText(taskIdText("MOD-3")));
  expect(onOpen).toHaveBeenLastCalledWith("01TASKMOD3");
  onOpen.mockClear();
  await user.dblClick(within(row("MOD-1")).getByText("Add the ore generation config"));
  expect(onOpen).not.toHaveBeenCalled();

  row("MOD-2").focus();
  await user.keyboard("{Enter}");
  expect(onOpen).toHaveBeenLastCalledWith("01TASKMOD2");
});

test("phoneRowsRenderTwoLines", () => {
  mockViewport(390);
  renderList();

  const first = row("MOD-1");
  expect(first).toHaveAttribute("data-layout", "stacked");
  // Everything is still in the row, so the stacking is only presentation.
  expect(within(first).getByText("Add the ore generation config")).toBeInTheDocument();
  expect(within(first).getByText("0.2.0")).toBeInTheDocument();
});

test("desktopRowsAreNotStacked", () => {
  mockViewport(1280);
  renderList();

  expect(row("MOD-1")).not.toHaveAttribute("data-layout");
});

test("phoneMilestoneChipIsOnLineTwoWithOrWithoutAMilestone", () => {
  mockViewport(390);
  renderList();

  // The stacked CSS puts the priority class on line one, so the milestone chip
  // (set or empty) must not carry it.
  for (const [id, name] of [
    ["MOD-1", "Milestone 0.2.0"],
    ["MOD-2", "Milestone none"],
  ] as const) {
    const chip = within(row(id)).getByRole("button", { name });
    const priority = within(row(id)).getByRole("button", { name: /^Priority/ });
    expect(chip.className).not.toBe(priority.className);
    expect(chip.className).not.toMatch(/priority/);
  }
});

test("resumeTimeShowsNextToTheBadge", () => {
  const today = new Date();
  today.setHours(15, 3, 0, 0);
  const later = new Date(today);
  later.setDate(later.getDate() + 2);
  tasks[0] = { ...tasks[0]!, agent_resume_at: today.toISOString() };
  tasks[1] = { ...hammer, agent_state: "your_turn", agent_resume_at: later.toISOString() };
  renderList();

  const first = row("MOD-1");
  expect(within(first).getByLabelText("Your turn")).toBeInTheDocument();
  const time = within(first).getByText("⏱ 15:03");
  expect(time).toHaveAttribute("title", today.toLocaleString());

  const other = within(row("MOD-2")).getByText(/^⏱ \d+\/\d+ 15:03$/);
  expect(other).toHaveAttribute("title", later.toLocaleString());
  expect(within(row("MOD-3")).queryByText(/⏱/)).not.toBeInTheDocument();
});
