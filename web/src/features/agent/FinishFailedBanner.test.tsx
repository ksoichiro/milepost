import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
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

test("hidesTheButtonWhenFinishingIsUnavailable", async () => {
  jobs(failed);
  server.use(
    http.get("*/api/v1/agent-sessions/status", () =>
      HttpResponse.json({ available: false, reason: "no token", finish_available: false }),
    ),
  );
  renderWithProviders(
    <FinishFailedBanner taskId="MOD-1" sessions={[session("2026-11-02T09:00:00Z")]} />,
  );

  expect(await screen.findByRole("alert")).toHaveTextContent("merge #2 failed");
  await waitFor(() =>
    expect(screen.queryByRole("button", { name: "Merge and finish" })).not.toBeInTheDocument(),
  );
});

test("hidesTheButtonWhileOffline", async () => {
  jobs(failed);
  const onLine = vi.spyOn(navigator, "onLine", "get").mockReturnValue(false);
  try {
    renderWithProviders(
      <FinishFailedBanner taskId="MOD-1" sessions={[session("2026-11-02T09:00:00Z")]} />,
    );
    expect(await screen.findByRole("alert")).toHaveTextContent("merge #2 failed");
    expect(screen.queryByRole("button", { name: "Merge and finish" })).not.toBeInTheDocument();
  } finally {
    onLine.mockRestore();
  }
});

test("retry hides cached merged pull requests until fresh candidates arrive", async () => {
  const user = userEvent.setup();
  jobs(agentJob({ ...failed, merged: ["https://github.com/o/r/pull/1"] }));
  let release!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const pr = (n: number) => ({
    url: `https://github.com/o/r/pull/${n}`,
    number: n,
    title: `Change ${n}`,
    state: "OPEN",
    mergeable: true,
    reason: "",
  });
  server.use(
    http.get("*/api/v1/tasks/MOD-1/finish-candidates", async () => {
      await gate;
      return HttpResponse.json({ candidates: [pr(2)] });
    }),
  );
  const bodies: unknown[] = [];
  server.use(
    http.post("*/api/v1/tasks/MOD-1/finish", async ({ request }) => {
      bodies.push(await request.json());
      return HttpResponse.json(agentJob(), { status: 202 });
    }),
  );
  const { queryClient } = renderWithProviders(<FinishFailedBanner taskId="MOD-1" sessions={[]} />);
  queryClient.setQueryDefaults(["task", "MOD-1", "finish-candidates"], { gcTime: 300000 });
  queryClient.setQueryData(["task", "MOD-1", "finish-candidates"], [pr(1), pr(2)]);
  await user.click(await screen.findByRole("button", { name: "Merge and finish" }));
  expect(screen.getByText("Checking pull requests...")).toBeInTheDocument();
  expect(screen.queryByRole("checkbox", { name: /#1/ })).not.toBeInTheDocument();
  expect(
    within(screen.getByRole("dialog")).getByRole("button", { name: "Merge and finish" }),
  ).toBeDisabled();
  release();
  expect(await screen.findByRole("checkbox", { name: /#2/ })).toBeChecked();
  expect(screen.queryByRole("checkbox", { name: /#1/ })).not.toBeInTheDocument();
  await user.click(
    within(screen.getByRole("dialog")).getByRole("button", { name: "Merge and finish" }),
  );
  await waitFor(() =>
    expect(bodies).toEqual([{ merge: ["https://github.com/o/r/pull/2"], status: "Done" }]),
  );
});
