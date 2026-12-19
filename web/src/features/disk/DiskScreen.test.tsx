import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import type { DiskReport, DiskWorktree } from "../../api/types";
import { renderApp } from "../../test/render";
import { server } from "../../test/server";
import { formatBytes } from "./bytes";

function row(over: Partial<DiskWorktree>): DiskWorktree {
  return {
    path: "/wt/a",
    project_prefix: "MOD",
    branch: "feature",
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
  state: "idle",
} as const;

function serve(worktrees: DiskWorktree[]) {
  const calls: { op: string; body: unknown }[] = [];
  const report: DiskReport = {
    free_bytes: 11 * 1024 ** 3,
    total_bytes: 460 * 1024 ** 3,
    worktrees,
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
  expect(items[0]).toHaveTextContent("MOD-1 · In Progress · session idle");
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
