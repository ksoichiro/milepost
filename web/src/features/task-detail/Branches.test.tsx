import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { afterEach, expect, test, vi } from "vitest";
import type { components } from "../../api/schema";
import { tasks } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { Branches } from "./Branches";

type Schemas = components["schemas"];

afterEach(() => {
  vi.restoreAllMocks();
});

const baseTask = tasks[0] as Schemas["Task"];

function branch(
  overrides: Partial<Schemas["TaskBranch"]> = {},
  merge: Partial<Schemas["BranchMerge"]> = {},
): Schemas["TaskBranch"] {
  return {
    id: "01BR1",
    task_id: baseTask.id,
    branch: "feat/x",
    head_sha: "0123456789abcdef0123456789abcdef01234567",
    agent_id: "",
    actor: "claude-code",
    created_at: "2026-11-06T11:00:00.000000000Z",
    updated_at: "2026-11-06T11:00:00.000000000Z",
    merge: { known: true, stage: "branch", merge_commit: "", tip: "", ...merge },
    ...overrides,
  };
}

function detail(branches: Schemas["TaskBranch"][]): Schemas["TaskDetail"] {
  return {
    ...baseTask,
    parent: { ...baseTask, id: "", display_id: "" },
    children: [],
    related: [],
    comments: [],
    activity: [],
    refinements: [],
    pull_requests: [],
    branches,
    agent_sessions: [],
    images: [],
  };
}

test("rendersNothingWithoutBranches", () => {
  renderWithProviders(<Branches task={detail([])} />);
  expect(screen.queryByText("Branches")).not.toBeInTheDocument();
});

test("showsBranchShortShaAndStage", () => {
  renderWithProviders(<Branches task={detail([branch()])} />);
  expect(screen.getByRole("heading", { name: "Branches" })).toBeInTheDocument();
  expect(screen.getByText("feat/x")).toBeInTheDocument();
  expect(screen.getByText("0123456")).toBeInTheDocument();
  expect(screen.getByText("Branch")).toBeInTheDocument();
});

test("showsMergedStageWithShortMergeCommit", () => {
  renderWithProviders(
    <Branches
      task={detail([branch({}, { stage: "merged", merge_commit: "fedcba9876543210fedcba98" })])}
    />,
  );
  expect(screen.getByText("Merged")).toBeInTheDocument();
  expect(screen.getByText("fedcba9")).toBeInTheDocument();
});

test("showsPushedStage", () => {
  renderWithProviders(<Branches task={detail([branch({}, { stage: "pushed" })])} />);
  expect(screen.getByText("Pushed")).toBeInTheDocument();
});

test("showsErrorHintWhenStateIsUnknown", () => {
  renderWithProviders(
    <Branches task={detail([branch({}, { known: false, error: "repository not found" })])} />,
  );
  expect(screen.getByText("repository not found")).toBeInTheDocument();
});

test("removeAsksThenDeletes", async () => {
  const user = userEvent.setup();
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  let deleted = "";
  server.use(
    http.delete("*/api/v1/tasks/:id/branches/:branchId", ({ params }) => {
      deleted = `${String(params.id)}/${String(params.branchId)}`;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<Branches task={detail([branch()])} />);

  await user.click(screen.getByRole("button", { name: "Remove branch feat/x" }));

  expect(confirm).toHaveBeenCalledWith("Remove branch feat/x from this task?");
  await waitFor(() => expect(deleted).toBe("MOD-1/01BR1"));
});

test("removeDeclinedDoesNotDelete", async () => {
  const user = userEvent.setup();
  vi.spyOn(window, "confirm").mockReturnValue(false);
  let called = false;
  server.use(
    http.delete("*/api/v1/tasks/:id/branches/:branchId", () => {
      called = true;
      return new HttpResponse(null, { status: 204 });
    }),
  );
  renderWithProviders(<Branches task={detail([branch()])} />);

  await user.click(screen.getByRole("button", { name: "Remove branch feat/x" }));

  expect(called).toBe(false);
});
