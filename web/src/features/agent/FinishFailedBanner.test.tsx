import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test } from "vitest";
import type { AgentSession } from "../../api/types";
import { agentJob } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { FinishFailedBanner } from "./FinishFailedBanner";

function session(createdAt: string): AgentSession {
  return { id: "s1", state: "idle", created_at: createdAt } as AgentSession;
}

function jobs(...items: ReturnType<typeof agentJob>[]) {
  server.use(http.get("*/api/v1/agent-jobs", () => HttpResponse.json({ items })));
}

const failed = agentJob({
  id: "F",
  state: "failed",
  error: "merge #2 failed",
  created_at: "2026-11-02T10:00:00Z",
  finished_at: "2026-11-02T10:05:00Z",
});

test("showsForAFailedNewestJobAndItsButtonOpensTheDialog", async () => {
  const user = userEvent.setup();
  jobs(failed);
  server.use(
    http.get("*/api/v1/tasks/MOD-1/finish-candidates", () => HttpResponse.json({ candidates: [] })),
  );
  renderWithProviders(
    <FinishFailedBanner taskId="MOD-1" sessions={[session("2026-11-02T09:00:00Z")]} />,
  );

  expect(await screen.findByRole("alert")).toHaveTextContent("merge #2 failed");
  await user.click(screen.getByRole("button", { name: "Merge and finish" }));
  expect(await screen.findByRole("dialog", { name: "Merge and finish MOD-1" })).toBeInTheDocument();
});

test("hidesAfterASessionStartedFollowingTheFailure", async () => {
  jobs(failed);
  renderWithProviders(
    <FinishFailedBanner taskId="MOD-1" sessions={[session("2026-11-02T11:00:00Z")]} />,
  );
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("hidesWhenANewerJobExists", async () => {
  jobs(agentJob({ id: "N", state: "succeeded", created_at: "2026-11-02T12:00:00Z" }), failed);
  renderWithProviders(<FinishFailedBanner taskId="MOD-1" sessions={[]} />);
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("ignoresAFailedStartJob", async () => {
  jobs(agentJob({ id: "S", kind: "start", state: "failed", error: "create worktree: boom" }));
  renderWithProviders(
    <FinishFailedBanner taskId="MOD-1" sessions={[session("2026-11-02T09:00:00Z")]} />,
  );
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

test("showsTheNewestFinishJobBehindAStartJob", async () => {
  jobs(
    agentJob({ id: "S", kind: "start", state: "succeeded", created_at: "2026-11-02T11:00:00Z" }),
    failed,
  );
  renderWithProviders(
    <FinishFailedBanner taskId="MOD-1" sessions={[session("2026-11-02T09:00:00Z")]} />,
  );
  expect(await screen.findByRole("alert")).toHaveTextContent("merge #2 failed");
});
