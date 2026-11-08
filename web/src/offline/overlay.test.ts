import { describe, expect, it } from "vitest";
import { tasks } from "../test/handlers";
import { overlayTask } from "./overlay";
import { enqueue } from "./queue";

const base = tasks[0]!;

describe("overlayTask", () => {
  it("putsAQueuedEditBackOnAFetchedRow", async () => {
    await enqueue({
      kind: "update",
      prefix: "MOD",
      taskId: base.display_id,
      patch: { title: "Mine" },
      baseUpdatedAt: base.updated_at,
      view: { title: "Mine" },
    });
    expect(overlayTask(base).title).toBe("Mine");
  });

  it("showsTheServersRowWhenTheTaskChangedSinceTheEdit", async () => {
    await enqueue({
      kind: "update",
      prefix: "MOD",
      taskId: base.display_id,
      patch: { title: "Mine" },
      baseUpdatedAt: "2020-01-01T00:00:00Z",
      view: { title: "Mine" },
    });
    expect(overlayTask(base).title).toBe(base.title);
  });

  it("ignoresEntriesThatNeedTheOwner", async () => {
    const { updateEntry } = await import("./queue");
    const entry = await enqueue({
      kind: "move",
      prefix: "MOD",
      taskId: base.display_id,
      move: { position: "top" },
      view: { rank: "a-" },
    });
    await updateEntry(entry.seq, { state: "failed", error: "gone" });
    expect(overlayTask(base).rank).toBe(base.rank);
  });
});
