import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import type { DiskReport, DiskRunner, DiskWorktree } from "../../api/types";
import { agentJob } from "../../test/handlers";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { formatBytes } from "./bytes";

function row(over: Partial<DiskWorktree>): DiskWorktree {
  return {
    runner_id: "local",
    path: "/wt/a",
    project_prefix: "MOD",
    branch: "feature",
    branch_state: "not_merged",
    registered: true,
    size_bytes: 1024 * 1024 * 1024 * 5,
    ignored_bytes: 1024 * 1024 * 1024 * 4,
    dirty: false,
    can_clean: true,
    can_remove: true,
    blocked_reason: "",
    ...over,
  };
}

const idleSession = {
  id: "S1",
  task_display_id: "MOD-1",
  task_title: "Task one",
  task_status: "In Progress",
  task_status_category: "in_progress",
  state: "idle",
} as const;

const gib = 1024 ** 3;
const local: DiskRunner = {
  id: "local",
  name: "local",
  error: "",
  free_bytes: 11 * gib,
  total_bytes: 460 * gib,
};

function serve(worktrees: DiskWorktree[], runners?: DiskRunner[]) {
  const calls: { op: string; body: unknown }[] = [];
  const report: DiskReport = {
    free_bytes: 11 * 1024 ** 3,
    total_bytes: 460 * 1024 ** 3,
    worktrees,
    ...(runners && { runners }),
  };
  server.use(
    http.get("*/api/v1/worktrees", () => HttpResponse.json(report)),
    http.post("*/api/v1/worktrees/clean", async ({ request }) => {
      calls.push({ op: "clean", body: await request.json() });
      return HttpResponse.json({ freed_bytes: 2048 });
    }),
    http.post("*/api/v1/worktrees/remove", async ({ request }) => {
      calls.push({ op: "remove", body: await request.json() });
      return new HttpResponse(null, { status: 204 });
    }),
    http.post("*/api/v1/tasks/:id/finish", async ({ request, params }) => {
      calls.push({ op: `finish ${String(params.id)}`, body: await request.json() });
      return HttpResponse.json(
        { id: "J1", task_id: "T", display_id: "MOD-1", state: "running" },
        { status: 202 },
      );
    }),
  );
  return calls;
}

test("formatBytesUsesBinaryUnits", () => {
  expect(formatBytes(512)).toBe("512 B");
  expect(formatBytes(1536)).toBe("1.5 KiB");
  expect(formatBytes(5 * 1024 ** 3)).toBe("5.0 GiB");
});

test("listsWorktreesWithSizesFreeSpaceAndTheSession", async () => {
  serve([
    row({ path: "/wt/big", session: idleSession }),
    row({ path: "/wt/gone", registered: false, branch: "", project_prefix: "", ignored_bytes: 0 }),
  ]);
  renderApp("/disk");

  expect(await screen.findByTestId("disk-free")).toHaveTextContent("Free: 11.0 GiB of 460.0 GiB");
  const items = within(await screen.findByRole("list", { name: "Worktrees" })).getAllByRole(
    "listitem",
  );
  expect(items).toHaveLength(2);
  expect(items[0]).toHaveTextContent("/wt/big");
  expect(items[0]).toHaveTextContent("5.0 GiB");
  expect(items[0]).toHaveTextContent("Ignored files: 4.0 GiB");
  expect(items[0]).toHaveTextContent("MOD-1 Task oneIn ProgressSession idle");
  expect(items[1]).toHaveTextContent("Not registered with git");
  expect(within(items[1] as HTMLElement).queryByRole("button", { name: "Clean cache" })).toBeNull();
});

test("cleanCacheSendsThePathAndReportsTheFreedSpace", async () => {
  const calls = serve([row({ path: "/wt/big", session: idleSession })]);
  const user = userEvent.setup();
  renderApp("/disk");

  await user.click(await screen.findByRole("button", { name: "Clean cache" }));

  await waitFor(() => expect(calls).toContainEqual({ op: "clean", body: { path: "/wt/big" } }));
});

test("disablesBothActionsWhileTheAgentWorks", async () => {
  serve([
    row({
      session: { ...idleSession, state: "running" },
      can_clean: false,
      can_remove: false,
      blocked_reason: "The agent is working",
    }),
  ]);
  renderApp("/disk");

  expect(await screen.findByRole("button", { name: "Clean cache" })).toBeDisabled();
  expect(screen.getByRole("button", { name: "Remove worktree" })).toBeDisabled();
  expect(screen.getAllByText("The agent is working").length).toBeGreaterThan(0);
});

test("removingASessionWorktreeFinishesItsTaskKeepingTheStatusAfterConfirming", async () => {
  const calls = serve([row({ path: "/wt/big", session: idleSession })]);
  const user = userEvent.setup();
  renderApp("/disk");

  await user.click(await screen.findByRole("button", { name: "Remove worktree" }));
  expect(calls).toHaveLength(0);
  expect(screen.getByText(/Remove \/wt\/big\?/)).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Confirm remove" }));

  await waitFor(() =>
    expect(calls).toContainEqual({
      op: "finish MOD-1",
      body: { merge: [], status: "In Progress" },
    }),
  );
});

test("theRowLeavesTheListOnceTheFinishJobHasRemovedTheWorktree", async () => {
  serve([row({ path: "/wt/big", session: idleSession })]);
  let removed = false;
  server.use(
    http.get("*/api/v1/worktrees", () =>
      HttpResponse.json({
        free_bytes: 1,
        total_bytes: 2,
        worktrees: removed ? [] : [row({ path: "/wt/big", session: idleSession })],
      }),
    ),
    // The job answers 202 first and removes the worktree afterwards.
    http.get("*/api/v1/agent-jobs/J1", () => {
      removed = true;
      return HttpResponse.json(agentJob({ id: "J1", state: "succeeded" }));
    }),
  );
  const user = userEvent.setup();
  renderApp("/disk");

  await user.click(await screen.findByRole("button", { name: "Remove worktree" }));
  await user.click(screen.getByRole("button", { name: "Confirm remove" }));

  await waitFor(() => expect(screen.queryByText("/wt/big")).not.toBeInTheDocument());
});

test("removingAWorktreeWithoutASessionUsesTheRemoveEndpoint", async () => {
  const calls = serve([row({ path: "/wt/manual" })]);
  const user = userEvent.setup();
  renderApp("/disk");

  await user.click(await screen.findByRole("button", { name: "Remove worktree" }));
  await user.click(screen.getByRole("button", { name: "Confirm remove" }));

  await waitFor(() => expect(calls).toContainEqual({ op: "remove", body: { path: "/wt/manual" } }));
});

test("cancelKeepsTheWorktree", async () => {
  const calls = serve([row({ path: "/wt/manual" })]);
  const user = userEvent.setup();
  renderApp("/disk");

  await user.click(await screen.findByRole("button", { name: "Remove worktree" }));
  await user.click(screen.getByRole("button", { name: "Cancel" }));

  expect(screen.getByRole("button", { name: "Remove worktree" })).toBeInTheDocument();
  expect(calls).toHaveLength(0);
});

test("removesAnUnregisteredEmptyDirectoryWithoutAsking", async () => {
  const calls = serve([row({ path: "/wt/gone", registered: false })]);
  const user = userEvent.setup();
  renderApp("/disk");

  await user.click(await screen.findByRole("button", { name: "Remove worktree" }));

  await waitFor(() => expect(calls).toContainEqual({ op: "remove", body: { path: "/wt/gone" } }));
});

test("aRowOpensItsTask", async () => {
  serve([row({ session: idleSession })]);
  const user = userEvent.setup();
  const { router } = renderApp("/disk");

  const link = await screen.findByRole("link", { name: "MOD-1 Task one" });
  expect(link).toHaveAttribute("href", "/p/MOD/tasks/MOD-1");
  await user.click(link);

  await waitFor(() => expect(router.state.location.pathname).toBe("/p/MOD/tasks/MOD-1"));
});

test("everyRowTypeShowsItsTaskOrThatThereIsNone", async () => {
  serve([
    row({ path: "/wt/working", session: { ...idleSession, state: "running" }, can_remove: false }),
    row({
      path: "/wt/finished",
      session: {
        ...idleSession,
        state: "finished",
        task_status: "Shipped",
        task_status_category: "done",
      },
    }),
    row({ path: "/wt/manual" }),
    row({ path: "/wt/left", registered: false, session: { ...idleSession, state: "finished" } }),
    row({ path: "/wt/gone", registered: false, branch: "", branch_state: "" }),
  ]);
  renderApp("/disk");

  const list = await screen.findByRole("list", { name: "Worktrees" });
  const items = within(list).getAllByRole("listitem");
  for (const i of [0, 1, 3]) {
    expect(within(items[i] as HTMLElement).getByRole("link")).toHaveTextContent("Task one");
  }
  expect(items[1]).toHaveTextContent("Shipped");
  expect(items[1]?.querySelector("[data-category='done']")).not.toBeNull();
  for (const i of [2, 4]) {
    expect(items[i]).toHaveTextContent("No task");
    expect(within(items[i] as HTMLElement).queryByRole("link")).toBeNull();
  }
  expect(items[4]).toHaveTextContent("Only this empty directory is deleted");
});

test.each([
  ["merged", "Merged"],
  ["pr_merged", "Pull request merged"],
  ["contained", "All commits in main"],
  ["not_merged", "Not merged"],
  ["unknown", "Merge state unknown"],
] as const)("showsTheBranchState %s", async (state, label) => {
  serve([row({ branch_state: state })]);
  renderApp("/disk");

  expect(await screen.findByText(label)).toBeInTheDocument();
});

test.each([
  {
    name: "unfinished session, not merged",
    over: { session: idleSession },
    texts: [
      "The branch feature stays with its commits, which are not merged yet.",
      "Every unfinished session of MOD-1 ends",
      "the task stays In Progress",
    ],
  },
  {
    name: "unfinished session, merged",
    over: { session: idleSession, branch_state: "merged" },
    texts: ["The branch feature is merged, so it can be deleted too."],
  },
  {
    name: "finished session, merged",
    over: { session: { ...idleSession, state: "finished" }, branch_state: "pr_merged" },
    texts: ["The branch feature stays. It is merged.", "the session of MOD-1 is already finished"],
  },
  {
    name: "no session, unknown",
    over: { branch_state: "unknown" },
    texts: ["Whether they are merged is unknown.", "no agent session uses this worktree"],
  },
  {
    name: "no branch",
    over: { branch: "", branch_state: "" },
    texts: ["commits made here that no branch holds can be lost"],
  },
] satisfies { name: string; over: Partial<DiskWorktree>; texts: string[] }[])(
  "saysWhatRemovingDoesBeforeConfirming: $name",
  async ({ over, texts }) => {
    const calls = serve([row({ path: "/wt/big", ...over })]);
    const user = userEvent.setup();
    renderApp("/disk");

    await user.click(await screen.findByRole("button", { name: "Remove worktree" }));

    const confirm = screen.getByRole("group", { name: "Remove /wt/big" });
    expect(confirm).toHaveTextContent("The directory, with 4.0 GiB of files git ignores");
    for (const text of texts) expect(confirm).toHaveTextContent(text);
    expect(calls).toHaveLength(0);
  },
);

test("anUnregisteredDirectoryOfAFinishedSessionUsesTheRemoveEndpoint", async () => {
  const calls = serve([
    row({ path: "/wt/left", registered: false, session: { ...idleSession, state: "finished" } }),
  ]);
  const user = userEvent.setup();
  renderApp("/disk");

  await user.click(await screen.findByRole("button", { name: "Remove worktree" }));

  await waitFor(() => expect(calls).toEqual([{ op: "remove", body: { path: "/wt/left" } }]));
});

test("groupsTheWorktreesByMachine", async () => {
  const user = userEvent.setup();
  const calls = serve(
    [
      row({ path: "/wt/a", project_prefix: "MOD" }),
      row({ path: "/wt/a", project_prefix: "RUN", runner_id: "R1" }),
    ],
    [
      local,
      { id: "R1", name: "studio", error: "", free_bytes: 3 * gib, total_bytes: 100 * gib },
      {
        id: "R2",
        name: "travel",
        error: "Runner travel is offline",
        free_bytes: 0,
        total_bytes: 0,
      },
    ],
  );
  renderApp("/disk");
  const studio = await screen.findByRole("region", { name: "studio" });
  expect(within(studio).getByText("Free: 3.0 GiB of 100.0 GiB")).toBeInTheDocument();
  expect(within(studio).getAllByRole("listitem")).toHaveLength(1);
  expect(within(studio).getByText("RUN")).toBeInTheDocument();
  expect(
    within(screen.getByRole("region", { name: "travel" })).getByText(
      "Not shown: Runner travel is offline",
    ),
  ).toBeInTheDocument();

  await user.click(within(studio).getByRole("button", { name: "Clean cache" }));
  await waitFor(() =>
    expect(calls).toEqual([{ op: "clean", body: { path: "/wt/a", runner_id: "R1" } }]),
  );
});
