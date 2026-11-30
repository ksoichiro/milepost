import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import type { ReactElement } from "react";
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

// The branch name is a link, so the component needs a router around it.
async function renderBranches(ui: ReactElement) {
  renderWithProviders(ui, { route: "/p/MOD" });
  await screen.findByRole("heading", { name: "Branches" });
}

test("rendersNothingWithoutBranches", () => {
  renderWithProviders(<Branches task={detail([])} />);
  expect(screen.queryByText("Branches")).not.toBeInTheDocument();
});

test("showsBranchShortShaAndStage", async () => {
  await renderBranches(<Branches task={detail([branch()])} />);
  expect(screen.getByRole("heading", { name: "Branches" })).toBeInTheDocument();
  expect(screen.getByText("feat/x")).toBeInTheDocument();
  expect(screen.getByText("0123456")).toBeInTheDocument();
  expect(screen.getByText("Branch")).toBeInTheDocument();
});

test("showsMergedStageWithShortMergeCommit", async () => {
  await renderBranches(
    <Branches
      task={detail([branch({}, { stage: "merged", merge_commit: "fedcba9876543210fedcba98" })])}
    />,
  );
  expect(screen.getByText("Merged")).toBeInTheDocument();
  expect(screen.getByText("fedcba9")).toBeInTheDocument();
});

const mergeCommit = "fedcba9876543210fedcba9876543210fedcba98";

test("showsNotReviewedLinkToTheMergedRow", async () => {
  await renderBranches(
    <Branches task={detail([branch({}, { stage: "merged", merge_commit: mergeCommit })])} />,
  );
  const link = screen.getByRole("link", { name: "Merge review: Not reviewed" });
  expect(link).toHaveAttribute("href", expect.stringContaining(`sha=${mergeCommit}`));
  expect(link).toHaveAttribute("href", expect.stringContaining("view=merged"));
});

test("showsOwnerMergedInsteadOfNotReviewed", async () => {
  await renderBranches(
    <Branches
      task={detail([
        branch({}, { stage: "merged", merge_commit: mergeCommit, owner_merged: true }),
      ])}
    />,
  );
  expect(screen.getByRole("link", { name: "Merge review: Owner merged" })).toBeInTheDocument();
});

test("showsTheVerdictAndNoteOfTheReview", async () => {
  const review = {
    verdict: "problem" as const,
    note: "broke the tests",
    actor: "owner",
    created_at: "2026-11-28T01:00:00Z",
    updated_at: "2026-11-28T01:00:00Z",
  };
  await renderBranches(
    <Branches
      task={detail([branch({}, { stage: "pushed", merge_commit: mergeCommit, review })])}
    />,
  );
  const link = screen.getByRole("link", { name: "Merge review: Problem" });
  expect(link).toHaveAttribute("title", expect.stringContaining("broke the tests"));
});

test("hasNoReviewLinkBeforeTheMerge", async () => {
  await renderBranches(<Branches task={detail([branch()])} />);
  expect(screen.queryByRole("link", { name: /Merge review/ })).not.toBeInTheDocument();
});

test("showsPushedStage", async () => {
  await renderBranches(<Branches task={detail([branch({}, { stage: "pushed" })])} />);
  expect(screen.getByText("Pushed")).toBeInTheDocument();
});

test("showsErrorHintWhenStateIsUnknown", async () => {
  await renderBranches(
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
  await renderBranches(<Branches task={detail([branch()])} />);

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
  await renderBranches(<Branches task={detail([branch()])} />);

  await user.click(screen.getByRole("button", { name: "Remove branch feat/x" }));

  expect(called).toBe(false);
});

test("linksTheBranchToItsRowInTheOverview", async () => {
  await renderBranches(<Branches task={detail([branch()])} />);
  const link = screen.getByRole("link", { name: "feat/x" });
  expect(link).toHaveAttribute("href", "/p/MOD/branches?branch=feat%2Fx");
});

test("showsTheBaseBranchAndItsTaskWhenNotMain", async () => {
  await renderBranches(
    <Branches
      task={detail([
        branch({ base: { branch: "pre", commit: "abc", task_ids: ["MOD-7"] } }),
        branch({
          id: "01BR2",
          branch: "other",
          base: { branch: "main", commit: "abc", task_ids: [] },
        }),
      ])}
    />,
  );
  expect(screen.getByText(/from pre/)).toBeInTheDocument();
  expect(screen.getByRole("link", { name: "MOD-7" })).toHaveAttribute("href", "/p/MOD/tasks/MOD-7");
  expect(screen.queryByText(/from main/)).not.toBeInTheDocument();
});
