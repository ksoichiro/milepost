import { onlineManager } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { isOnline, markNetworkError, markNetworkOk } from "../lib/online";
import { getEntries } from "../offline/queue";
import { toast } from "../components/Toast";
import { failWith500, holdWrites, seedLabels, tasks, writes } from "../test/handlers";
import { server } from "../test/server";
import { createTestQueryClient, createWrapper } from "../test/render";
import {
  useAddComment,
  useAnswerAgent,
  useCreateLabel,
  useCreateTask,
  useDeleteChat,
  useSetChatDone,
  useDeleteLabel,
  useMoveTask,
  useUpdateLabel,
  useUpdateTask,
} from "./mutations";
import type { Task } from "./types";
import { queryKeys, useAgentSession, useLookups, useTasks } from "./queries";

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

test("closingATaskWithARunningTurnAsksThenConfirms", async () => {
  server.use(
    http.patch(
      "*/api/v1/tasks/:id",
      () =>
        HttpResponse.json(
          {
            title: "Conflict",
            status: 409,
            detail: "MOD-2 has an agent turn in progress. Confirm with stop_sessions",
          },
          { status: 409 },
        ),
      { once: true },
    ),
  );
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
  const view = setup();
  await loaded(view);

  view.result.current.update.mutate({ id: "MOD-2", patch: { status: "Done" } });

  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
  expect(confirm).toHaveBeenCalledTimes(1);
  expect(toastError).not.toHaveBeenCalled();
  expect(writes).toEqual([
    { method: "PATCH", id: "MOD-2", body: { status: "Done", stop_sessions: true } },
  ]);
  confirm.mockRestore();
});

test("closingATaskStaysOpenWhenTheOwnerDeclines", async () => {
  server.use(
    http.patch("*/api/v1/tasks/:id", () =>
      HttpResponse.json(
        { title: "Conflict", status: 409, detail: "MOD-2 needs stop_sessions" },
        { status: 409 },
      ),
    ),
  );
  const confirm = vi.spyOn(window, "confirm").mockReturnValue(false);
  const view = setup();
  await loaded(view);

  view.result.current.update.mutate({ id: "MOD-2", patch: { status: "Done" } });

  await waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
  await waitFor(() => expect(view.result.current.update.isError).toBe(true));
  expect(toastError).not.toHaveBeenCalled();
  expect(
    view.result.current.list.data?.find((t) => t.display_id === "MOD-2")?.status_name,
  ).not.toBe("Done");
  confirm.mockRestore();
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

test("priorityChangeWithoutPositionPlacesRowAfterTheLastRowOfTheNewGroup", async () => {
  const view = setup();
  await loaded(view);
  const release = holdWrites();

  // MOD-1 (P0, first by rank) joins P2, whose only row is MOD-2.
  view.result.current.update.mutate({ id: "MOD-1", patch: { priority: "P2" } });

  await waitFor(() => {
    const order = view.result.current.list.data?.map((task) => task.display_id) ?? [];
    expect(order.indexOf("MOD-1")).toBeGreaterThan(order.indexOf("MOD-2"));
  });
  release();
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
});

test("taskEditsAreQueuedAndKeptOnScreenWhenOffline", async () => {
  const view = setup();
  await loaded(view);
  writes.length = 0;
  const before = view.result.current.list.data?.find((task) => task.display_id === "MOD-2");
  markNetworkError();
  try {
    view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Edited offline" } });
    await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
    // Nothing was sent and nothing was rolled back.
    expect(writes).toEqual([]);
    expect(toastError).not.toHaveBeenCalled();
    expect(titleOf(view, "MOD-2")).toBe("Edited offline");
    expect(getEntries()).toMatchObject([
      {
        kind: "update",
        taskId: "MOD-2",
        patch: { title: "Edited offline" },
        baseUpdatedAt: before?.updated_at,
        view: { title: "Edited offline" },
        state: "pending",
      },
    ]);
  } finally {
    markNetworkOk();
  }
});

// A real browser tells TanStack Query it is offline (navigator.onLine), and by
// default that parks a mutation before mutationFn runs, so it never reaches the
// queue. jsdom does not do this by itself, hence the explicit switch.
test("queuedWritesRunWhileTheBrowserReportsOffline", async () => {
  const view = setup();
  await loaded(view);
  onlineManager.setOnline(false);
  markNetworkError();
  try {
    view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Parked?" } });
    await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
    expect(getEntries()).toHaveLength(1);
  } finally {
    onlineManager.setOnline(true);
    markNetworkOk();
  }
});

test("aMoveIsQueuedWhenOfflineWithItsNewRank", async () => {
  const view = setup();
  await loaded(view);
  markNetworkError();
  try {
    view.result.current.move.mutate({ id: "MOD-3", move: { position: "top" } });
    await waitFor(() => expect(view.result.current.move.isSuccess).toBe(true));
    const [entry] = getEntries();
    expect(entry).toMatchObject({ kind: "move", taskId: "MOD-3", move: { position: "top" } });
    expect(entry?.kind === "move" && typeof entry.view.rank).toBe("string");
  } finally {
    markNetworkOk();
  }
});

test("anEditThatFailsAtTheNetworkLevelIsQueuedToo", async () => {
  server.use(http.patch("*/api/v1/tasks/:id", () => HttpResponse.error()));
  const view = setup();
  await loaded(view);
  try {
    view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Dropped in a tunnel" } });
    await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));
    expect(getEntries()).toHaveLength(1);
    expect(isOnline()).toBe(false);
    expect(titleOf(view, "MOD-2")).toBe("Dropped in a tunnel");
  } finally {
    markNetworkOk();
  }
});

test("aNewWriteJoinsTheQueueInsteadOfOvertakingIt", async () => {
  const view = setup();
  await loaded(view);
  const { enqueue } = await import("../offline/queue");
  await enqueue({ kind: "comment", prefix: "MOD", taskId: "MOD-1", body: "older" });
  writes.length = 0;

  view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Newer" } });
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));

  // The connection is up, yet nothing was sent ahead of the older entry.
  expect(writes).toEqual([]);
  expect(getEntries().map((entry) => entry.kind)).toEqual(["comment", "update"]);
});

test("aWriteToAnotherTaskIsNotHeldBackByAConflictElsewhere", async () => {
  const view = setup();
  await loaded(view);
  const { enqueue, updateEntry } = await import("../offline/queue");
  const stuck = await enqueue({
    kind: "update",
    prefix: "MOD",
    taskId: "MOD-1",
    patch: { title: "a" },
    baseUpdatedAt: "v0",
    view: {},
  });
  await updateEntry(stuck.seq, { state: "conflict" });
  await enqueue({
    kind: "update",
    prefix: "MOD",
    taskId: "MOD-1",
    patch: { title: "b" },
    baseUpdatedAt: "v0",
    view: {},
  });
  writes.length = 0;

  view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Sent at once" } });
  await waitFor(() => expect(view.result.current.update.isSuccess).toBe(true));

  expect(writes).toEqual([{ method: "PATCH", id: "MOD-2", body: { title: "Sent at once" } }]);
});

test("aRefusedEditIsNotQueued", async () => {
  server.use(failWith500("patch", "*/api/v1/tasks/:id"));
  const view = setup();
  await loaded(view);
  view.result.current.update.mutate({ id: "MOD-2", patch: { title: "Refused" } });
  await waitFor(() => expect(toastError).toHaveBeenCalled());
  expect(getEntries()).toEqual([]);
});

test("aTaskCreatedOfflineIsQueued", async () => {
  const queryClient = createTestQueryClient();
  const view = renderHook(() => useCreateTask("MOD"), { wrapper: createWrapper(queryClient) });
  markNetworkError();
  try {
    view.result.current.mutate({ title: "Made in the subway" });
    await waitFor(() => expect(view.result.current.isSuccess).toBe(true));
    expect(view.result.current.data).toBeNull();
    expect(writes).toEqual([]);
    expect(getEntries()).toMatchObject([
      { kind: "create", prefix: "MOD", input: { title: "Made in the subway" } },
    ]);
  } finally {
    markNetworkOk();
  }
});

test("aCommentIsQueuedOfflineButNotOneWithImages", async () => {
  const queryClient = createTestQueryClient();
  const view = renderHook(() => useAddComment("MOD-1"), { wrapper: createWrapper(queryClient) });
  markNetworkError();
  try {
    view.result.current.mutate({ body: "Later" });
    await waitFor(() => expect(view.result.current.isSuccess).toBe(true));
    expect(getEntries()).toMatchObject([{ kind: "comment", taskId: "MOD-1", body: "Later" }]);

    view.result.current.mutate({ body: "With a picture", imageIds: ["img"] });
    await waitFor(() => expect(toastError).toHaveBeenCalled());
    expect(toastError.mock.calls[0]?.[0]).toBe("You are offline");
    expect(getEntries()).toHaveLength(1);
  } finally {
    markNetworkOk();
  }
});

test("otherWritesStillFailFastWhenOffline", async () => {
  const queryClient = createTestQueryClient();
  const view = renderHook(() => useCreateLabel("MOD"), { wrapper: createWrapper(queryClient) });
  markNetworkError();
  try {
    view.result.current.mutate({ name: "never sent" });
    await waitFor(() => expect(toastError).toHaveBeenCalled());
    expect(toastError.mock.calls[0]?.[0]).toBe("You are offline");
    expect(writes).toEqual([]);
    expect(getEntries()).toEqual([]);
  } finally {
    markNetworkOk();
  }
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

test("markingAChatDoneOrDeletingItRefreshesTheAttentionCount", async () => {
  server.use(
    http.patch("*/api/v1/agent-sessions/c1", () => HttpResponse.json({ id: "c1", kind: "chat" })),
    http.delete("*/api/v1/agent-sessions/c1", () => new HttpResponse(null, { status: 204 })),
    http.get("*/api/v1/projects/MOD/chats", () => HttpResponse.json({ items: [] })),
  );
  const queryClient = createTestQueryClient();
  const view = renderHook(() => ({ done: useSetChatDone(), remove: useDeleteChat() }), {
    wrapper: createWrapper(queryClient),
  });
  const invalidated = vi.spyOn(queryClient, "invalidateQueries");
  const attention = JSON.stringify(queryKeys.agentAttention);
  const invalidatedKeys = () =>
    invalidated.mock.calls.map((call) => JSON.stringify(call[0]?.queryKey));

  view.result.current.done.mutate({ prefix: "MOD", sessionId: "c1", done: true });
  await waitFor(() => expect(view.result.current.done.isSuccess).toBe(true));
  expect(invalidatedKeys()).toContain(attention);

  invalidated.mockClear();
  view.result.current.remove.mutate({ prefix: "MOD", sessionId: "c1" });
  await waitFor(() => expect(view.result.current.remove.isSuccess).toBe(true));
  expect(invalidatedKeys()).toContain(attention);
});

test("deletingAChatKeepsItsSessionQueryUntilNobodyWatchesIt", async () => {
  let gets = 0;
  server.use(
    http.get("*/api/v1/agent-sessions/c1", () => {
      gets++;
      return HttpResponse.json({ id: "c1", kind: "chat" });
    }),
    http.get("*/api/v1/projects/MOD/chats", () => HttpResponse.json({ items: [] })),
    http.delete("*/api/v1/agent-sessions/c1", () => new HttpResponse(null, { status: 204 })),
  );
  const queryClient = createTestQueryClient();
  const view = renderHook(() => ({ session: useAgentSession("c1"), remove: useDeleteChat() }), {
    wrapper: createWrapper(queryClient),
  });
  await waitFor(() => expect(view.result.current.session.data).toBeDefined());

  view.result.current.remove.mutate({ prefix: "MOD", sessionId: "c1" });
  await waitFor(() => expect(view.result.current.remove.isSuccess).toBe(true));
  // The page still showing the chat re-renders before the route changes. It
  // must neither refetch (a 404) nor lose the data it is showing.
  view.rerender();
  await new Promise((resolve) => setTimeout(resolve, 50));
  expect(gets).toBe(1);
  expect(view.result.current.session.data).toBeDefined();

  view.unmount();
  await waitFor(() =>
    expect(
      queryClient.getQueryCache().find({ queryKey: queryKeys.agentSession("c1") }),
    ).toBeUndefined(),
  );
});

test.each([
  { request_id: "allow", behavior: "allow" as const },
  { request_id: "deny", behavior: "deny" as const },
  {
    request_id: "question",
    behavior: "allow" as const,
    updated_input: { answers: { Choice: "Yes" } },
  },
])("answering $request_id refreshes attention and task chat badges", async (answer) => {
  server.use(
    http.post("*/api/v1/agent-sessions/c1/answers", () => new HttpResponse(null, { status: 204 })),
  );
  const queryClient = createTestQueryClient();
  const keys = [
    queryKeys.agentAttention,
    queryKeys.projectChats("MOD"),
    [...queryKeys.projectChats("MOD"), "task", "MOD-1"],
    queryKeys.helpChats,
  ];
  for (const key of keys) queryClient.setQueryData(key, []);
  const view = renderHook(() => useAnswerAgent("c1"), { wrapper: createWrapper(queryClient) });
  await view.result.current.mutateAsync(answer);
  for (const key of keys) expect(queryClient.getQueryState(key)?.isInvalidated).toBe(true);
});
