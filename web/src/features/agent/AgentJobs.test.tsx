import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { agentJob } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { AgentJobs } from "./AgentJobs";

test("listsNewestFirstWithStateMergedPullRequestsAndError", async () => {
  server.use(
    http.get("*/api/v1/agent-jobs", () =>
      HttpResponse.json({
        items: [
          agentJob({
            id: "A",
            state: "failed",
            created_at: "2026-11-02T10:00:00Z",
            error: "merge #2 failed",
            merged: ["https://github.com/o/r/pull/1"],
          }),
          agentJob({
            id: "B",
            state: "succeeded",
            created_at: "2026-11-02T11:00:00Z",
            merged: ["https://github.com/o/r/pull/3", "https://github.com/o/r/pull/4"],
          }),
        ],
      }),
    ),
  );
  renderWithProviders(<AgentJobs taskId="MOD-1" />);
  await userEvent.setup().click(await screen.findByRole("button", { name: /Job history/ }));

  const rows = await screen.findAllByRole("listitem");
  expect(rows).toHaveLength(2);
  expect(rows[0]).toHaveTextContent("succeeded");
  expect(rows[0]).toHaveTextContent("merged 2 pull requests");
  expect(rows[1]).toHaveTextContent("failed");
  expect(rows[1]).toHaveTextContent("merged 1 pull request");
  expect(rows[1]).toHaveTextContent("merge #2 failed");
});

test("rendersNothingWithoutJobs", async () => {
  const { container } = renderWithProviders(<AgentJobs taskId="MOD-1" />);
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(container).toBeEmptyDOMElement();
});

test("showsKeptWorktreeAndCopiesItsPath", async () => {
  const user = userEvent.setup();
  server.use(
    http.get("*/api/v1/agent-jobs", () =>
      HttpResponse.json({
        items: [agentJob({ state: "succeeded", kept_worktrees: ["/w/one"] })],
      }),
    ),
  );
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  renderWithProviders(<AgentJobs taskId="MOD-1" />);
  await user.click(await screen.findByRole("button", { name: /Job history/ }));
  expect(await screen.findByText("/w/one")).toBeInTheDocument();
  expect(screen.getByText("Kept worktrees")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Copy /w/one" }));
  expect(writeText).toHaveBeenCalledWith("/w/one");
});

test("listsStartJobsInTheJobHistory", async () => {
  server.use(
    http.get("*/api/v1/agent-jobs", () =>
      HttpResponse.json({
        items: [
          agentJob({
            kind: "start",
            state: "failed",
            session_id: "s1",
            error: "create worktree: boom",
          }),
        ],
      }),
    ),
  );
  renderWithProviders(<AgentJobs taskId="MOD-1" />);
  await userEvent.setup().click(await screen.findByRole("button", { name: /Job history/ }));
  const row = await screen.findByRole("listitem");
  expect(row).toHaveTextContent("start");
  expect(row).toHaveTextContent("create worktree: boom");
});

test("linksEachMergedPullRequest", async () => {
  server.use(
    http.get("*/api/v1/agent-jobs", () =>
      HttpResponse.json({
        items: [
          agentJob({
            state: "succeeded",
            merged: ["https://github.com/o/r/pull/3", "branch:feature"],
          }),
        ],
      }),
    ),
  );
  renderWithProviders(<AgentJobs taskId="MOD-1" />);
  await userEvent.setup().click(await screen.findByRole("button", { name: /Job history/ }));

  const link = await screen.findByRole("link", { name: "https://github.com/o/r/pull/3" });
  expect(link).toHaveAttribute("href", "https://github.com/o/r/pull/3");
  // A merge into a branch has no page to open.
  expect(screen.getByText("branch:feature")).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "branch:feature" })).not.toBeInTheDocument();
});

test("showsTheSessionAStartJobBroughtUp", async () => {
  server.use(
    http.get("*/api/v1/agent-jobs", () =>
      HttpResponse.json({
        items: [
          agentJob({ id: "S", kind: "start", state: "succeeded", session_id: "01SESSION" }),
          agentJob({ id: "F", kind: "finish", state: "succeeded" }),
        ],
      }),
    ),
  );
  renderWithProviders(<AgentJobs taskId="MOD-1" />);
  await userEvent.setup().click(await screen.findByRole("button", { name: /Job history/ }));
  const rows = await screen.findAllByRole("listitem");
  expect(rows[0]).toHaveTextContent("01SESSION");
  expect(rows[1]).not.toHaveTextContent("session");
});
