import { renderHook, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { markNetworkError, markNetworkOk } from "../lib/online";
import { toast } from "../components/Toast";
import { failWith500, holdWrites, seedLabels, tasks, writes } from "../test/handlers";
import { server } from "../test/server";
import { createTestQueryClient, createWrapper } from "../test/render";
import {
  useCreateLabel,
  useCreateTask,
  useDeleteLabel,
  useMoveTask,
  useStartPaseo,
  useUpdateLabel,
  useUpdateTask,
} from "./mutations";
import { ApiError } from "./client";
import type { Task } from "./types";
import { queryKeys, useLookups, useTask, useTasks } from "./queries";

// The list and the lookups stay observed, as they are on screen: an
// unobserved query would be dropped as soon as it is written.
function setup() {
  const queryClient = createTestQueryClient();
  const view = renderHook(
    () => ({
      list: useTasks("MOD", "", false),
      lookups: useLookups("MOD"),
      update: useUpdateTask("MOD"),
      move: useMoveTask("MOD"),
    }),
    { wrapper: createWrapper(queryClient) },
  );
  return { queryClient, ...view };
}

async function loaded(view: ReturnType<typeof setup>) {
  await waitFor(() => {
    expect(view.result.current.list.data).toBeDefined();
    expect(view.result.current.lookups.isPending).toBe(false);
  });
}

function titleOf(view: ReturnType<typeof setup>, displayId: string) {
  return view.result.current.list.data?.find((task) => task.display_id === displayId)?.title;
}

let toastError: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  toastError = vi.spyOn(toast, "error");
});

afterEach(() => {
  toastError.mockRestore();
});

test("updateTaskAppliesOptimisticallyThenServerValue", async () => {
  const view = setup();
  await loaded(view);
  const release = holdWrites();

  view.result.current.update.mutate({
    id: "MOD-2",
    patch: { title: "Retitled", priority: "P0", status: "In Progress" },
  });

  // In flight: the cache already shows the patch, with the status resolved
  // through the lookups.
  await waitFor(() => expect(titleOf(view, "MOD-2")).toBe("Retitled"));
  const optimistic = view.result.current.list.data?.find((task) => task.display_id === "MOD-2");
  expect(optimistic).toMatchObject({
    priority: "P0",
    status_name: "In Progress",
    status_category: "in_progress",
  });

  // The server decides the final title; it replaces the optimistic one.
  const stored = tasks.find((task) => task.display_id === "MOD-2");
  release();
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
  expect(writes).toEqual([
    {
      method: "PATCH",
      id: "MOD-2",
      body: { title: "Retitled", priority: "P0", status: "In Progress" },
    },
  ]);
  expect(stored?.title).toBe("Retitled");
  await waitFor(() => expect(view.result.current.list.isFetching).toBe(false));
  expect(titleOf(view, "MOD-2")).toBe("Retitled");
});

test("updateTaskKeepsCachedPrBadgesUntilTheRefetch", async () => {
  const view = setup();
  await loaded(view);
  const badge = {
    number: 5,
    url: "https://github.com/o/r/pull/5",
    state: "OPEN",
    is_draft: false,
    checks: "passing",
    mergeable: "MERGEABLE",
    checked_at: null,
    watching: false,
  };
  view.queryClient.setQueriesData<Task[]>({ queryKey: queryKeys.tasksPrefix("MOD") }, (list) =>
    list?.map((task) => (task.display_id === "MOD-2" ? { ...task, pr_badges: [badge] } : task)),
  );
  // The refetch after the write is held, so only the write response is seen.
  server.use(http.get("*/api/v1/tasks", () => new Promise(() => {})));

  view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Retitled" } });
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));

  const row = view.result.current.list.data?.find((task) => task.display_id === "MOD-2");
  expect(row?.title).toBe("Retitled");
  expect(row?.pr_badges).toEqual([badge]);
});

test("updateTaskRevertsAndToastsOn500", async () => {
  const view = setup();
  await loaded(view);
  const original = titleOf(view, "MOD-2");

  // The refetch after the failure never answers, so only the revert itself can
  // put the old title back; a refetch could otherwise mask a missing revert.
  let fail = () => {};
  const gate = new Promise<void>((resolve) => {
    fail = resolve;
  });
  server.use(
    http.patch("*/api/v1/tasks/:id", async () => {
      await gate;
      return HttpResponse.json(
        { title: "Internal Server Error", status: 500, detail: "database is locked" },
        { status: 500 },
      );
    }),
    http.get("*/api/v1/tasks", () => new Promise<never>(() => {})),
  );

  view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Never saved" } });

  await waitFor(() => expect(titleOf(view, "MOD-2")).toBe("Never saved"));
  fail();

  await waitFor(() => expect(view.result.current.update.isError).toBe(true));
  expect(toastError).toHaveBeenCalledWith("database is locked", { retry: expect.any(Function) });
  expect(titleOf(view, "MOD-2")).toBe(original);
});

test("retryFromToastResends", async () => {
  server.use(failWith500("patch", "*/api/v1/tasks/:id", { once: true }));
  const view = setup();
  await loaded(view);

  view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Second time lucky" } });
  await waitFor(() => expect(toastError).toHaveBeenCalledTimes(1));
  const retry = (toastError.mock.calls[0]?.[1] as { retry: () => void }).retry;

  retry();

  await waitFor(() => expect(titleOf(view, "MOD-2")).toBe("Second time lucky"));
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
  // The failed attempt never reached the recording handler; the retry did,
  // with the original body.
  expect(writes).toEqual([{ method: "PATCH", id: "MOD-2", body: { title: "Second time lucky" } }]);
});

test("moveTaskSendsBeforeNeighborDisplayId", async () => {
  const view = setup();
  await loaded(view);
  const release = holdWrites();

  view.result.current.move.mutate({ id: "MOD-3", move: { before: "MOD-2" } });

  // In flight: MOD-3 already sits between MOD-1 and MOD-2.
  await waitFor(() =>
    expect(view.result.current.list.data?.map((task) => task.display_id)).toEqual([
      "MOD-1",
      "MOD-3",
      "MOD-2",
    ]),
  );
  release();
  await waitFor(() => expect(view.result.current.move.isSuccess).toBe(true));
  expect(writes).toEqual([{ method: "POST", id: "MOD-3", body: { before: "MOD-2" } }]);
  await waitFor(() => expect(view.result.current.list.isFetching).toBe(false));
  expect(view.result.current.list.data?.map((task) => task.display_id)).toEqual([
    "MOD-1",
    "MOD-3",
    "MOD-2",
  ]);
});

test("patchWithBeforePlacesRowOptimistically", async () => {
  const view = setup();
  await loaded(view);
  const release = holdWrites();

  view.result.current.update.mutate({ id: "MOD-3", patch: { priority: "P0", before: "MOD-2" } });

  // In flight: MOD-3 has the new priority and sits between MOD-1 and MOD-2.
  await waitFor(() =>
    expect(view.result.current.list.data?.map((task) => task.display_id)).toEqual([
      "MOD-1",
      "MOD-3",
      "MOD-2",
    ]),
  );
  const placed = view.result.current.list.data?.find((task) => task.display_id === "MOD-3");
  expect(placed?.priority).toBe("P0");
  expect(placed !== undefined && placed.rank > "a0" && placed.rank < "a1").toBe(true);
  release();
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
});

test("mutationsFailFastWhenOffline", async () => {
  const view = setup();
  await loaded(view);
  writes.length = 0;
  const before = titleOf(view, "MOD-2");
  // Every title the cache ever holds, so a flash of the optimistic patch that
  // is rolled back before the test looks is still caught.
  const seen = new Set<string | undefined>();
  const unsubscribe = view.queryClient.getQueryCache().subscribe(() => {
    for (const [, data] of view.queryClient.getQueriesData<{ display_id: string; title: string }[]>(
      {
        queryKey: ["tasks"],
      },
    )) {
      seen.add(data?.find((task) => task.display_id === "MOD-2")?.title);
    }
  });
  markNetworkError();
  try {
    view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Never sent" } });
    await waitFor(() => expect(toastError).toHaveBeenCalled());
    expect(toastError.mock.calls[0]?.[0]).toBe("You are offline");
    expect(titleOf(view, "MOD-2")).toBe(before);
    expect(seen.has("Never sent")).toBe(false);
    expect(writes).toEqual([]);
  } finally {
    unsubscribe();
    markNetworkOk();
  }
});

test("reportedMutationsFailFastWhenOffline", async () => {
  const queryClient = createTestQueryClient();
  const invalidate = vi.spyOn(queryClient, "invalidateQueries");
  const view = renderHook(() => useCreateTask("MOD"), { wrapper: createWrapper(queryClient) });
  markNetworkError();
  try {
    view.result.current.mutate({ title: "Never sent" });
    await waitFor(() => expect(toastError).toHaveBeenCalled());
    expect(toastError.mock.calls[0]?.[0]).toBe("You are offline");
    expect(writes).toEqual([]);
  } finally {
    markNetworkOk();
    invalidate.mockRestore();
  }
});

function paseoSetup() {
  const queryClient = createTestQueryClient();
  const view = renderHook(
    () => ({
      list: useTasks("MOD", "", false),
      task: useTask("MOD-1"),
      start: useStartPaseo("MOD-1"),
    }),
    { wrapper: createWrapper(queryClient) },
  );
  return { queryClient, ...view };
}

test("startPaseoInvalidatesTask", async () => {
  const view = paseoSetup();
  await waitFor(() => expect(view.result.current.task.data).toBeDefined());
  const detail = view.result.current.task.data;
  server.use(
    http.post("*/api/v1/tasks/:id/paseo-start", () =>
      HttpResponse.json({ agent_id: "abc", task: detail }),
    ),
  );
  const invalidate = vi.spyOn(view.queryClient, "invalidateQueries");

  view.result.current.start.mutate({ prompt: "go" });

  await waitFor(() => expect(view.result.current.start.isSuccess).toBe(true));
  expect(view.result.current.start.data?.agent_id).toBe("abc");
  const keys = invalidate.mock.calls.map(([filters]) => filters?.queryKey);
  expect(keys).toContainEqual(queryKeys.task("MOD-1"));
  expect(keys).toContainEqual(["tasks"]);
  expect(toastError).not.toHaveBeenCalled();
});

test("startPaseoErrorKeepsAgentId", async () => {
  const view = paseoSetup();
  await waitFor(() => expect(view.result.current.task.data).toBeDefined());
  server.use(
    http.post("*/api/v1/tasks/:id/paseo-start", () =>
      HttpResponse.json(
        {
          title: "Internal Server Error",
          status: 500,
          detail: "database is locked",
          agent_id: "abc",
        },
        { status: 500 },
      ),
    ),
  );
  const invalidate = vi.spyOn(view.queryClient, "invalidateQueries");

  view.result.current.start.mutate({ prompt: "go" });

  await waitFor(() => expect(view.result.current.start.isError).toBe(true));
  const error = view.result.current.start.error;
  expect(error).toBeInstanceOf(ApiError);
  expect((error as ApiError).agentId).toBe("abc");
  const keys = invalidate.mock.calls.map(([filters]) => filters?.queryKey);
  expect(keys).toContainEqual(queryKeys.task("MOD-1"));
  // The dialog shows the error inline.
  expect(toastError).not.toHaveBeenCalled();
});

test("updateTaskLabelsRebuildsChipsFromTheLabelLookup", async () => {
  seedLabels();
  const view = setup();
  await loaded(view);
  const release = holdWrites();

  view.result.current.update.mutate({ id: "MOD-2", patch: { labels: ["needs design", "bug"] } });

  await waitFor(() => {
    const row = view.result.current.list.data?.find((task) => task.display_id === "MOD-2");
    expect(row?.labels?.map((label) => label.name)).toEqual(["bug", "needs design"]);
  });
  release();
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
});

test("useLookupsReturnsLabels", async () => {
  seedLabels();
  const view = setup();
  await loaded(view);
  expect(view.result.current.lookups.labels?.map((label) => label.name)).toEqual([
    "bug",
    "needs design",
  ]);
});

test("labelWritesRefreshLabelsAndTaskQueries", async () => {
  seedLabels();
  const queryClient = createTestQueryClient();
  const view = renderHook(
    () => ({
      lookups: useLookups("MOD"),
      create: useCreateLabel("MOD"),
      update: useUpdateLabel("MOD"),
      remove: useDeleteLabel("MOD"),
    }),
    { wrapper: createWrapper(queryClient) },
  );
  await waitFor(() => expect(view.result.current.lookups.isPending).toBe(false));
  const invalidated = vi.spyOn(queryClient, "invalidateQueries");

  view.result.current.create.mutate({ name: "fresh" });
  await waitFor(() => expect(view.result.current.create.isSuccess).toBe(true));
  await waitFor(() =>
    expect(view.result.current.lookups.labels?.map((label) => label.name)).toContain("fresh"),
  );

  view.result.current.update.mutate({ id: "01LABEL0", patch: { name: "defect" } });
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
  view.result.current.remove.mutate("01LABEL1");
  await waitFor(() => expect(view.result.current.remove.isSuccess).toBe(true));

  const keys = invalidated.mock.calls.map((call) => JSON.stringify(call[0]?.queryKey));
  expect(keys).toContain(JSON.stringify(["tasks", "MOD"]));
  expect(keys).toContain(JSON.stringify(["task"]));
  expect(keys).toContain(JSON.stringify(["projects", "MOD", "labels"]));
});
