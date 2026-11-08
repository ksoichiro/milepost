import { expect, it } from "vitest";
import { rewindTarget } from "./rewindTarget";
import type { TimelineItem } from "./timeline";

const owner = (n: number, images = 0): TimelineItem => ({
  kind: "owner",
  key: `owner-${n}`,
  seq: n,
  text: "hi",
  images: Array.from({ length: images }, () => ({ id: "i.png", mediaType: "image/png" })),
});
const reply: TimelineItem = { kind: "text", key: "text-2-0", seq: 2, text: "ok" };

it("offersTheLastOwnerMessageOfAnIdleSession", () => {
  expect(rewindTarget([owner(1), reply, owner(3)], "idle", "claude")).toBe("owner-3");
  expect(rewindTarget([owner(1), reply, owner(3)], "stopped", "claude")).toBe("owner-3");
});

it("offersNothingWhenItCannotBeRewound", () => {
  const items = [owner(1), reply, owner(3)];
  expect(rewindTarget(items, "running", "claude")).toBeUndefined();
  expect(rewindTarget(items, "finished", "claude")).toBeUndefined();
  expect(rewindTarget(items, "idle", "codex")).toBeUndefined();
  // The first message has nothing before it to return to.
  expect(rewindTarget([owner(1), reply], "idle", "claude")).toBeUndefined();
  expect(rewindTarget([reply], "idle", "claude")).toBeUndefined();
  // Editing would drop the images.
  expect(rewindTarget([owner(1), reply, owner(3, 1)], "idle", "claude")).toBeUndefined();
}
);
