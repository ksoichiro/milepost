import { QueryClient } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import { tasks } from "../test/handlers";
import { server } from "../test/server";
import { enqueue, getEntries, loadQueue } from "./queue";
import { flushQueue } from "./replay";
import type { NewEntry } from "./types";

const stale = {
  status: 409,
  title: "Conflict",
  detail: "conflict: task MOD-1 was modified at 2026-11-08T00:00:00Z",
};

function update(taskId: string, title: string, base: string | null): NewEntry {
  return {
    kind: "update",
    prefix: "MOD",
    taskId,
    patch: { title },
    baseUpdatedAt: base,
    view: { title },
  };
}

function problem(status: number, detail: string) {
  return HttpResponse.json({ status, title: detail, detail }, { status });
}

describe("flushQueue", () => {
  it("sendsEntriesInOrderAndChainsUpdatedAt", async () => {
    const seen: { title?: string; expected?: string }[] = [];
    let version = 0;
    server.use(
      http.patch("*/api/v1/tasks/:id", async ({ request }) => {
        const body = (await request.json()) as { title?: string; expected_updated_at?: string };
        seen.push({ title: body.title, expected: body.expected_updated_at });
        version += 1;
        return HttpResponse.json({ ...tasks[0], updated_at: `v${version}` });
      }),
    );
    await enqueue(update("MOD-1", "first", "v0"));
    await enqueue(update("MOD-1", "second", "v0"));

    const outcome = await flushQueue(new QueryClient());

    expect(seen).toEqual([
      { title: "first", expected: "v0" },
      { title: "second", expected: "v1" },
    ]);
    expect(outcome).toMatchObject({ sent: 2, waiting: 0 });
    expect(getEntries()).toEqual([]);
  });

  it("stopsAtANetworkErrorAndKeepsTheEntry", async () => {
    server.use(http.patch("*/api/v1/tasks/:id", () => HttpResponse.error()));
    await enqueue(update("MOD-1", "x", "v0"));
    await enqueue(update("MOD-2", "y", "v0"));

    const outcome = await flushQueue(new QueryClient());

    expect(outcome).toMatchObject({ sent: 0, stopped: true });
    expect(getEntries().map((e) => e.state)).toEqual(["pending", "pending"]);
  });

  it("marksAStaleEditAsConflictAndHoldsOnlyThatTask", async () => {
    const sent: string[] = [];
    server.use(
      http.patch("*/api/v1/tasks/MOD-1", () => HttpResponse.json(stale, { status: 409 })),
      http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json({ ...tasks[0], title: "theirs" })),
      http.patch("*/api/v1/tasks/:id", async ({ params }) => {
        sent.push(String(params.id));
        return HttpResponse.json(tasks[1]);
      }),
    );
    await enqueue(update("MOD-1", "mine", "v0"));
    await enqueue(update("MOD-1", "mine again", "v0"));
    await enqueue(update("MOD-2", "other", "v0"));

    await flushQueue(new QueryClient());

    expect(sent).toEqual(["MOD-2"]);
    expect(getEntries().map((e) => [e.kind === "create" ? "" : e.taskId, e.state])).toEqual([
      ["MOD-1", "conflict"],
      ["MOD-1", "pending"],
    ]);
  });

  it("dropsAConflictWhoseValuesTheServerAlreadyHas", async () => {
    server.use(
      http.patch("*/api/v1/tasks/MOD-1", () => HttpResponse.json(stale, { status: 409 })),
      http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json({ ...tasks[0], title: "mine" })),
    );
    await enqueue(update("MOD-1", "mine", "v0"));

    const outcome = await flushQueue(new QueryClient());

    expect(outcome).toMatchObject({ sent: 1, waiting: 0 });
  });

  it("marksARefusalAsFailedWithTheServersMessage", async () => {
    server.use(http.patch("*/api/v1/tasks/:id", () => problem(422, "title is required")));
    await enqueue(update("MOD-1", "x", "v0"));

    await flushQueue(new QueryClient());

    expect(getEntries()[0]).toMatchObject({ state: "failed", error: "title is required" });
  });

  it("doesNotTreatAnOrdinary409AsAConflict", async () => {
    server.use(http.patch("*/api/v1/tasks/:id", () => problem(409, "needs stop_sessions")));
    await enqueue(update("MOD-1", "x", "v0"));

    await flushQueue(new QueryClient());

    expect(getEntries()[0]?.state).toBe("failed");
  });

  it("skipsACommentThatAlreadyReachedTheServer", async () => {
    let posts = 0;
    server.use(
      http.get("*/api/v1/tasks/MOD-1", () =>
        HttpResponse.json({
          ...tasks[0],
          comments: [
            {
              id: "c1",
              task_id: "t",
              actor: "owner",
              body: "hello",
              created_at: new Date(Date.now() + 1000).toISOString(),
              updated_at: new Date().toISOString(),
              images: null,
            },
          ],
        }),
      ),
      http.post("*/api/v1/tasks/MOD-1/comments", () => {
        posts += 1;
        return HttpResponse.json({}, { status: 201 });
      }),
    );
    const entry = await enqueue({ kind: "comment", prefix: "MOD", taskId: "MOD-1", body: "hello" });
    const { updateEntry } = await import("./queue");
    await updateEntry(entry.seq, { maybeSent: true });

    await flushQueue(new QueryClient());

    expect(posts).toBe(0);
    expect(getEntries()).toEqual([]);
  });

  it("marksAnInterruptedCreationAsMaybeSent", async () => {
    server.use(http.post("*/api/v1/projects/MOD/tasks", () => HttpResponse.error()));
    await enqueue({ kind: "create", prefix: "MOD", input: { title: "New" } });

    await flushQueue(new QueryClient());

    expect(getEntries()[0]).toMatchObject({ state: "pending", maybeSent: true });
  });

  it("keepsTheQueueAcrossAReload", async () => {
    await enqueue(update("MOD-1", "x", "v0"));
    // A fresh page reads the queue back from IndexedDB.
    const { resetMirrorForTests } = await import("./queue");
    resetMirrorForTests();
    expect(getEntries()).toEqual([]);
    await loadQueue();
    expect(getEntries()).toHaveLength(1);
  });

  it("sendsACommentOnceWhenTheLiveAttemptLostItsAnswer", async () => {
    let posts = 0;
    server.use(
      http.get("*/api/v1/tasks/MOD-1", () =>
        HttpResponse.json({
          ...tasks[0],
          comments: [
            {
              id: "c1",
              task_id: "t",
              actor: "owner",
              body: "hello",
              created_at: new Date().toISOString(),
              updated_at: new Date().toISOString(),
              images: null,
            },
          ],
        }),
      ),
      http.post("*/api/v1/tasks/MOD-1/comments", () => {
        posts += 1;
        return HttpResponse.json({}, { status: 201 });
      }),
    );
    await enqueue({
      kind: "comment",
      prefix: "MOD",
      taskId: "MOD-1",
      body: "hello",
      maybeSent: true,
    });

    await flushQueue(new QueryClient());

    expect(posts).toBe(0);
    expect(getEntries()).toEqual([]);
  });

  it("doesNotTrustACachedAnswerWhenLookingForASentEntry", async () => {
    let posts = 0;
    server.use(
      http.get("*/api/v1/tasks/MOD-1", () =>
        HttpResponse.json({ ...tasks[0], comments: [] }, { headers: { "X-Milepost-Cached": "1" } }),
      ),
      http.post("*/api/v1/tasks/MOD-1/comments", () => {
        posts += 1;
        return HttpResponse.json({}, { status: 201 });
      }),
    );
    await enqueue({
      kind: "comment",
      prefix: "MOD",
      taskId: "MOD-1",
      body: "hello",
      maybeSent: true,
    });

    const outcome = await flushQueue(new QueryClient());

    // Neither sent (it might be a duplicate) nor dropped: it waits.
    expect(outcome).toMatchObject({ stopped: true });
    expect(posts).toBe(0);
    expect(getEntries()).toHaveLength(1);
  });

  it("recordsThatARiskyEntryMayHaveBeenSentBeforeSendingIt", async () => {
    let seenFlag: boolean | undefined;
    server.use(
      http.post("*/api/v1/projects/MOD/tasks", () => {
        seenFlag = getEntries()[0]?.maybeSent;
        return HttpResponse.error();
      }),
    );
    await enqueue({ kind: "create", prefix: "MOD", input: { title: "New" } });

    await flushQueue(new QueryClient());

    expect(seenFlag).toBe(true);
  });

  it("doesNotBringBackAnEntryAnotherTabAlreadyRemoved", async () => {
    const entry = await enqueue(update("MOD-1", "x", "v0"));
    // Another tab sent it: gone from IndexedDB, still in this tab's mirror.
    const { dbDelete } = await import("./db");
    await dbDelete(entry.seq);
    const { updateEntry } = await import("./queue");

    await updateEntry(entry.seq, { state: "pending", baseUpdatedAt: "v9" });

    const { dbAll } = await import("./db");
    expect(await dbAll()).toEqual([]);
    expect(getEntries()).toEqual([]);
  });
});
