import { screen, waitFor } from "@testing-library/react";
import { HttpResponse, http } from "msw";
import { expect, test, vi } from "vitest";
import { useRunningFinish } from "../../api/queries";
import { toast } from "../../components/Toast";
import { agentJob } from "../../test/handlers";
import { renderWithProviders } from "../../test/render";
import { server } from "../../test/server";
import { useFinishJobWatch } from "./useFinishJobWatch";

let routerRef: { state: { location: { pathname: string; search: unknown } } } | undefined;
const opens = { action: { label: "Open", onClick: expect.any(Function) } };

function Probe() {
  useFinishJobWatch("MOD-1");
  return null;
}

function serve(current: () => ReturnType<typeof agentJob>) {
  server.use(http.get("*/api/v1/agent-jobs", () => HttpResponse.json({ items: [current()] })));
}

async function run(
  start: ReturnType<typeof agentJob>,
  end: ReturnType<typeof agentJob>,
): Promise<{ info: ReturnType<typeof vi.spyOn>; error: ReturnType<typeof vi.spyOn> }> {
  const info = vi.spyOn(toast, "info");
  const error = vi.spyOn(toast, "error");
  let job = start;
  serve(() => job);
  const rendered = renderWithProviders(<Probe />, { route: "/" });
  const client = rendered.queryClient;
  routerRef = "router" in rendered ? rendered.router : undefined;
  // The first load is history: no toast for a job seen only as it is.
  await waitFor(() => expect(client.getQueryData(["agent-jobs", "MOD-1"])).toBeDefined());
  expect(info).not.toHaveBeenCalled();
  job = end;
  await client.invalidateQueries({ queryKey: ["agent-jobs", "MOD-1"] });
  return { info, error };
}

test("toastsOnceWhenAJobSucceeds", async () => {
  const { info } = await run(
    agentJob(),
    agentJob({
      state: "succeeded",
      merged: ["https://github.com/o/r/pull/1", "https://github.com/o/r/pull/2"],
    }),
  );
  await waitFor(() =>
    expect(info).toHaveBeenCalledWith("Finished MOD-1, merged 2 pull requests", opens),
  );
  expect(info).toHaveBeenCalledTimes(1);
});

test("warnsWhenAFinishedJobKeptWorktrees", async () => {
  const warning = vi.spyOn(toast, "warning");
  await run(
    agentJob(),
    agentJob({
      state: "succeeded",
      merged: ["https://github.com/o/r/pull/1"],
      kept_worktrees: ["/w/a"],
    }),
  );
  await waitFor(() =>
    expect(warning).toHaveBeenCalledWith(
      "Finished MOD-1, merged 1 pull request, 1 worktree kept",
      opens,
    ),
  );
});

test("staysQuietAboutAMergeJob", async () => {
  const merge = { kind: "merge" as const };
  const { info, error } = await run(
    agentJob(merge),
    agentJob({ ...merge, state: "failed", error: "merge #2 failed" }),
  );
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(info).not.toHaveBeenCalled();
  expect(error).not.toHaveBeenCalled();
});

test("toastsTheErrorWhenAJobFails", async () => {
  const { error } = await run(agentJob(), agentJob({ state: "failed", error: "merge #2 failed" }));
  await waitFor(() => expect(error).toHaveBeenCalledWith("merge #2 failed", opens));
});

test("usesSingularAndOmitsTheCountWhenNothingMerged", async () => {
  const one = await run(
    agentJob(),
    agentJob({ state: "succeeded", merged: ["https://github.com/o/r/pull/1"] }),
  );
  await waitFor(() =>
    expect(one.info).toHaveBeenCalledWith("Finished MOD-1, merged 1 pull request", opens),
  );
});

test("fallsBackWhenAFailedJobHasNoError", async () => {
  const { error } = await run(agentJob(), agentJob({ state: "failed", error: "" }));
  await waitFor(() => expect(error).toHaveBeenCalledWith("Finish failed", opens));
});

test("toastsTheReasonWhenAStartJobFails", async () => {
  const { error } = await run(
    agentJob({ kind: "start" }),
    agentJob({ kind: "start", state: "failed", error: "create worktree: boom" }),
  );
  await waitFor(() => expect(error).toHaveBeenCalledWith("create worktree: boom", opens));
  expect(error).not.toHaveBeenCalledWith("Finish failed", opens);
});

test("fallsBackWhenAFailedStartJobHasNoError", async () => {
  const { error } = await run(
    agentJob({ kind: "start" }),
    agentJob({ kind: "start", state: "failed", error: "" }),
  );
  await waitFor(() => expect(error).toHaveBeenCalledWith("Start failed", opens));
});

test("saysNothingWhenAStartJobSucceeds", async () => {
  const { info, error } = await run(
    agentJob({ kind: "start" }),
    agentJob({ kind: "start", state: "succeeded" }),
  );
  // Give the watch a chance to react to the refetch.
  await new Promise((resolve) => setTimeout(resolve, 100));
  expect(info).not.toHaveBeenCalled();
  expect(error).not.toHaveBeenCalled();
});

test("toastsAStartJobThatFailedBeforeItWasSeenRunning", async () => {
  const error = vi.spyOn(toast, "error");
  let jobs = [agentJob({ id: "OLD", kind: "start", state: "succeeded" })];
  server.use(http.get("*/api/v1/agent-jobs", () => HttpResponse.json({ items: jobs })));
  const rendered = renderWithProviders(<Probe />, { route: "/" });
  const client = rendered.queryClient;
  routerRef = "router" in rendered ? rendered.router : undefined;
  await waitFor(() => expect(client.getQueryData(["agent-jobs", "MOD-1"])).toBeDefined());
  jobs = [
    agentJob({ id: "NEW", kind: "start", state: "failed", error: "create worktree: boom" }),
    ...jobs,
  ];
  await client.invalidateQueries({ queryKey: ["agent-jobs", "MOD-1"] });
  await waitFor(() => expect(error).toHaveBeenCalledWith("create worktree: boom", opens));
  expect(error).toHaveBeenCalledTimes(1);
});

function RunningProbe() {
  return <span>{useRunningFinish("MOD-1") ? "finish running" : "no finish"}</span>;
}

test("aRunningStartJobIsNotARunningFinish", async () => {
  serve(() => agentJob({ kind: "start" }));
  renderWithProviders(<RunningProbe />);
  expect(await screen.findByText("no finish")).toBeInTheDocument();
});

test("aRunningFinishJobIsARunningFinish", async () => {
  serve(() => agentJob());
  renderWithProviders(<RunningProbe />);
  expect(await screen.findByText("finish running")).toBeInTheDocument();
});

test("openButtonShowsTheAgentTabOfTheTask", async () => {
  const warning = vi.spyOn(toast, "warning");
  await run(agentJob(), agentJob({ state: "succeeded", kept_worktrees: ["/w/a"] }));
  await waitFor(() => expect(warning).toHaveBeenCalled());
  const action = warning.mock.calls[0]?.[1]?.action;
  action?.onClick();
  await waitFor(() => expect(routerRef?.state.location.pathname).toBe("/p/MOD/tasks/MOD-1"));
  expect(routerRef?.state.location.search).toEqual({ tab: "agent" });
});
