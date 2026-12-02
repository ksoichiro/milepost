import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import type { components } from "../../api/schema";
import { relationScans, tasks, writes } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { Related } from "./Related";

type Schemas = components["schemas"];

const baseTask = tasks[0] as Schemas["Task"];

function detail(related: Schemas["RelatedTask"][]): Schemas["TaskDetail"] {
  return {
    ...baseTask,
    parent: { ...baseTask, id: "", display_id: "" },
    children: [],
    related,
    comments: [],
    activity: [],
    refinements: [],
    pull_requests: [],
    branches: [],
    agent_sessions: [],
    images: [],
  };
}

test("labelsEachDirectedKind", () => {
  renderWithProviders(
    <Related
      task={detail([
        { display_id: "MOD-2", title: "a", kind: "blocks" },
        { display_id: "MOD-3", title: "b", kind: "blocked_by" },
        { display_id: "MOD-4", title: "c", kind: "duplicates" },
        { display_id: "MOD-5", title: "d", kind: "duplicated_by" },
        { display_id: "MOD-6", title: "e", kind: "related" },
      ])}
    />,
  );
  for (const label of ["Blocks", "Blocked by", "Duplicates", "Duplicated by"]) {
    expect(screen.getByText(label)).toBeInTheDocument();
  }
});

test("offersRelationKindsWithExplanations", async () => {
  renderWithProviders(<Related task={detail([])} />);
  await userEvent.click(screen.getByRole("button", { name: "Add" }));
  for (const name of ["Related", "Prerequisite", "Dependent", "Original"]) {
    expect(screen.getByRole("option", { name: new RegExp(name) })).toBeInTheDocument();
  }
});

test.each(["Related", "Prerequisite", "Dependent", "Original"])(
  "opens task search for %s",
  async (kind) => {
    renderWithProviders(<Related task={detail([])} />);
    await userEvent.click(screen.getByRole("button", { name: "Add" }));
    await userEvent.click(screen.getByRole("option", { name: new RegExp(kind) }));
    expect(screen.getByRole("combobox", { name: "Search tasks" })).toBeInTheDocument();
  },
);

function candidate(
  overrides: Partial<Schemas["RelationCandidate"]> = {},
): Schemas["RelationCandidate"] {
  return {
    id: "c1",
    scan_id: "s1",
    display_id: "MOD-2",
    title: "Same thing",
    kind: "duplicates",
    reason: "Both export CSV.",
    status: "pending",
    decided_at: null,
    created_at: "2026-01-01T00:00:00Z",
    ...overrides,
  };
}

function scan(overrides: Partial<Schemas["RelationScan"]> = {}): Schemas["RelationScan"] {
  return {
    id: "s1",
    task_id: baseTask.id,
    state: "succeeded",
    actor: "owner",
    backend: "claude",
    compared: 5,
    error: "",
    created_at: "2026-01-01T00:00:00Z",
    finished_at: "2026-01-01T00:01:00Z",
    candidates: [candidate()],
    ...overrides,
  };
}

test("findDuplicatesStartsAScan", async () => {
  renderWithProviders(<Related task={detail([])} />);
  await userEvent.click(screen.getByRole("button", { name: "Find duplicates" }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "POST",
      id: `${baseTask.display_id}/relation-scans`,
      body: null,
    }),
  );
});

test("showsACardPerPendingCandidateAndLinksIt", async () => {
  relationScans.push(
    scan({ candidates: [candidate(), candidate({ id: "c2", status: "dismissed" })] }),
  );
  renderWithProviders(<Related task={detail([])} />);
  expect(await screen.findByText("Looks like a duplicate of")).toBeInTheDocument();
  expect(screen.getByText("Both export CSV.")).toBeInTheDocument();
  expect(screen.getAllByRole("button", { name: "Link" })).toHaveLength(1);
  await userEvent.click(screen.getByRole("button", { name: "Link" }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "relation-candidates/c1",
      body: { status: "linked" },
    }),
  );
});

test("dismissSendsDismissed", async () => {
  relationScans.push(scan());
  renderWithProviders(<Related task={detail([])} />);
  await userEvent.click(await screen.findByRole("button", { name: "Dismiss" }));
  await waitFor(() =>
    expect(writes).toContainEqual({
      method: "PATCH",
      id: "relation-candidates/c1",
      body: { status: "dismissed" },
    }),
  );
});

test("reportsARunningFailedAndEmptyScan", async () => {
  relationScans.push(scan({ state: "running", candidates: [] }));
  const { unmount } = renderWithProviders(<Related task={detail([])} />);
  expect(await screen.findByText(/Looking for duplicate/)).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Find duplicates" })).toBeDisabled();
  unmount();

  relationScans.length = 0;
  relationScans.push(scan({ state: "failed", error: "Not signed in.", candidates: [] }));
  const failed = renderWithProviders(<Related task={detail([])} />);
  expect(await screen.findByRole("alert")).toHaveTextContent("Not signed in.");
  failed.unmount();

  relationScans.length = 0;
  relationScans.push(scan({ candidates: [] }));
  renderWithProviders(<Related task={detail([])} />);
  expect(
    await screen.findByText(/No duplicate or related tasks found among 5/),
  ).toBeInTheDocument();
});
