import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { createTestQueryClient, createWrapper } from "../test/render";
import { tasks } from "../test/handlers";
import { server } from "../test/server";
import { QueueBadge } from "./QueueBadge";
import { enqueue, getEntries, updateEntry } from "./queue";

const server1 = { ...tasks[0]!, title: "Theirs", updated_at: "2026-11-08T10:00:00Z" };

function mount(compact = false) {
  return render(<QueueBadge compact={compact} />, {
    wrapper: createWrapper(createTestQueryClient()),
  });
}

async function queueConflict() {
  const entry = await enqueue({
    kind: "update",
    prefix: "MOD",
    taskId: "MOD-1",
    patch: { title: "Mine" },
    baseUpdatedAt: "2026-11-08T09:00:00Z",
    view: { title: "Mine" },
  });
  await updateEntry(entry.seq, { state: "conflict", error: "was modified at" });
  return entry;
}

let confirm: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  confirm = vi.spyOn(window, "confirm").mockReturnValue(true);
});
afterEach(() => confirm.mockRestore());

test("showsNothingWhileTheQueueIsEmpty", () => {
  mount();
  expect(screen.queryByRole("button", { name: /Queued changes/ })).toBeNull();
});

test("countsWaitingEntriesAndFlagsThoseThatNeedTheOwner", async () => {
  await enqueue({ kind: "comment", prefix: "MOD", taskId: "MOD-1", body: "later" });
  mount();
  expect(await screen.findByRole("button", { name: "Queued changes: 1 queued" })).toBeVisible();

  await queueConflict();
  expect(
    await screen.findByRole("button", { name: "Queued changes: 1 needs attention" }),
  ).toBeVisible();
});

test("compactBadgeKeepsItsAccessibleNameAndShowsTheRelevantCount", async () => {
  await enqueue({ kind: "comment", prefix: "MOD", taskId: "MOD-1", body: "later" });
  mount(true);
  expect(await screen.findByRole("button", { name: "Queued changes: 1 queued" })).toHaveTextContent(
    /^1$/,
  );
  await queueConflict();
  expect(
    await screen.findByRole("button", { name: "Queued changes: 1 needs attention" }),
  ).toHaveTextContent(/^1$/);
});

test("aConflictShowsBothVersionsAndUseMineSendsAgainAgainstTheServersVersion", async () => {
  let sent: { title?: string; expected_updated_at?: string } | undefined;
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(server1)),
    http.patch("*/api/v1/tasks/MOD-1", async ({ request }) => {
      sent = (await request.json()) as typeof sent;
      return HttpResponse.json({ ...server1, title: "Mine" });
    }),
  );
  await queueConflict();
  const user = userEvent.setup();
  mount();

  await user.click(await screen.findByRole("button", { name: /Queued changes/ }));
  const dialog = await screen.findByRole("dialog");
  const row = await within(dialog).findByRole("row", { name: /Title/ });
  expect(within(row).getByText("Mine")).toBeVisible();
  expect(within(row).getByText("Theirs")).toBeVisible();

  await user.click(within(dialog).getByRole("button", { name: "Use mine" }));

  await waitFor(() => expect(getEntries()).toEqual([]));
  expect(sent).toEqual({ title: "Mine", expected_updated_at: server1.updated_at });
});

test("useTheServersDiscardsTheEditWithoutSending", async () => {
  let patches = 0;
  server.use(
    http.get("*/api/v1/tasks/MOD-1", () => HttpResponse.json(server1)),
    http.patch("*/api/v1/tasks/MOD-1", () => {
      patches += 1;
      return HttpResponse.json(server1);
    }),
  );
  await queueConflict();
  const user = userEvent.setup();
  mount();

  await user.click(await screen.findByRole("button", { name: /Queued changes/ }));
  await user.click(await screen.findByRole("button", { name: "Use the server's" }));

  await waitFor(() => expect(getEntries()).toEqual([]));
  expect(patches).toBe(0);
});

test("aFailedEntryCanBeRetriedOrDiscardedAfterConfirming", async () => {
  const entry = await enqueue({
    kind: "comment",
    prefix: "MOD",
    taskId: "MOD-1",
    body: "my words",
  });
  await updateEntry(entry.seq, { state: "failed", error: "task is archived" });
  server.use(
    http.post("*/api/v1/tasks/MOD-1/comments", () => HttpResponse.json({}, { status: 201 })),
  );
  const user = userEvent.setup();
  mount();

  await user.click(await screen.findByRole("button", { name: /Queued changes/ }));
  const dialog = await screen.findByRole("dialog");
  expect(within(dialog).getByText("task is archived")).toBeVisible();

  confirm.mockReturnValueOnce(false);
  await user.click(within(dialog).getByRole("button", { name: "Discard" }));
  expect(confirm.mock.calls[0]?.[0]).toContain("my words");
  expect(getEntries()).toHaveLength(1);

  await user.click(within(dialog).getByRole("button", { name: "Retry" }));
  await waitFor(() => expect(getEntries()).toEqual([]));
});

test("thePanelStaysClosedForAnEntryQueuedAfterTheLastOneWasDiscarded", async () => {
  await enqueue({ kind: "comment", prefix: "MOD", taskId: "MOD-1", body: "first" });
  const user = userEvent.setup();
  mount();
  await user.click(await screen.findByRole("button", { name: /Queued changes/ }));
  await user.click(await screen.findByRole("button", { name: "Discard" }));
  await waitFor(() => expect(getEntries()).toEqual([]));

  await enqueue({ kind: "comment", prefix: "MOD", taskId: "MOD-1", body: "second" });

  expect(await screen.findByRole("button", { name: /Queued changes/ })).toBeVisible();
  expect(screen.queryByRole("dialog")).toBeNull();
});
