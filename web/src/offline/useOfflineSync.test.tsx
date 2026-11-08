import { renderHook, waitFor } from "@testing-library/react";
import { http, HttpResponse } from "msw";
import { expect, test } from "vitest";
import { tasks } from "../test/handlers";
import { createWrapper } from "../test/render";
import { server } from "../test/server";
import { enqueue, getEntries } from "./queue";
import { useOfflineSync } from "./useOfflineSync";

test("sendsTheQueueOnStartWhenTheServerAnswers", async () => {
  let sent = 0;
  server.use(
    http.patch("*/api/v1/tasks/:id", () => {
      sent += 1;
      return HttpResponse.json(tasks[0]);
    }),
  );
  await enqueue({
    kind: "update",
    prefix: "MOD",
    taskId: "MOD-1",
    patch: { title: "Kept on the device" },
    baseUpdatedAt: tasks[0]!.updated_at,
    view: { title: "Kept on the device" },
  });

  renderHook(() => useOfflineSync(), { wrapper: createWrapper() });

  await waitFor(() => expect(getEntries()).toEqual([]));
  expect(sent).toBe(1);
});

test("sendsAgainWhenTheBrowserComesBackOnline", async () => {
  server.use(http.patch("*/api/v1/tasks/:id", () => HttpResponse.error()));
  await enqueue({
    kind: "update",
    prefix: "MOD",
    taskId: "MOD-1",
    patch: { title: "x" },
    baseUpdatedAt: tasks[0]!.updated_at,
    view: { title: "x" },
  });
  renderHook(() => useOfflineSync(), { wrapper: createWrapper() });
  // The first attempt fails at the network level and leaves the entry.
  await waitFor(() => expect(getEntries()).toHaveLength(1));

  server.use(http.patch("*/api/v1/tasks/:id", () => HttpResponse.json(tasks[0])));
  window.dispatchEvent(new Event("online"));

  await waitFor(() => expect(getEntries()).toEqual([]));
});
