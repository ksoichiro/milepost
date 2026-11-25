import { expect, test, vi } from "vitest";
import {
  browserVideoCodec,
  extractVideoFrames,
  frameEdge,
  frameTimes,
  isVideo,
  type VideoCodec,
  type VideoInfo,
  type VideoSession,
} from "./videoFrames";
import { maxImageBytes } from "./downscaleImage";

function fakeCodec(info: VideoInfo, frameSize = 100) {
  const frameAt = vi.fn<VideoSession["frameAt"]>(
    async () => new Blob([new Uint8Array(frameSize)], { type: "image/jpeg" }),
  );
  const close = vi.fn();
  const open = vi.fn(async () => ({ info, frameAt, close }));
  const codec: VideoCodec = { open };
  return { codec, frameAt, close, open };
}

const clip = (name = "clip.mp4", type = "video/mp4") =>
  new File([new Uint8Array(10)], name, { type });

test("recognizes MP4 and WebM only", () => {
  expect(isVideo(clip())).toBe(true);
  expect(isVideo(clip("a.webm", "video/webm"))).toBe(true);
  expect(isVideo(clip("a.mov", "video/quicktime"))).toBe(false);
  expect(isVideo(clip("a.png", "image/png"))).toBe(false);
});

test("samples the middle of equal slices", () => {
  expect(frameTimes(8, 4)).toEqual([1, 3, 5, 7]);
  expect(frameTimes(3, 1)).toEqual([1.5]);
});

test("returns the frames as JPEG files named after the video, in order", async () => {
  const { codec, frameAt, close } = fakeCodec({ duration: 8, width: 640, height: 480 });
  const frames = await extractVideoFrames(clip("screen.rec.mp4"), 4, codec);
  expect(frames.map((f) => f.name)).toEqual([
    "screen.rec-frame-1.jpg",
    "screen.rec-frame-2.jpg",
    "screen.rec-frame-3.jpg",
    "screen.rec-frame-4.jpg",
  ]);
  expect(frames.every((f) => f.type === "image/jpeg")).toBe(true);
  expect(frameAt.mock.calls.map((c) => c[0])).toEqual([1, 3, 5, 7]);
  expect(frameAt).toHaveBeenCalledWith(1, 640, 480);
  expect(close).toHaveBeenCalledTimes(1);
});

test("scales a large video to the frame edge", async () => {
  const { codec, frameAt } = fakeCodec({ duration: 2, width: 3840, height: 2160 });
  await extractVideoFrames(clip(), 1, codec);
  expect(frameAt).toHaveBeenCalledWith(1, frameEdge, 720);
});

test("rejects a video that cannot be opened", async () => {
  const open = vi.fn(async () => {
    throw new Error("decode");
  });
  await expect(extractVideoFrames(clip("bad.mp4"), 4, { open })).rejects.toThrow(
    "bad.mp4 could not be read as a video",
  );
});

test("rejects a video without a usable length and closes it", async () => {
  const { codec, close } = fakeCodec({ duration: Infinity, width: 640, height: 480 });
  await expect(extractVideoFrames(clip(), 4, codec)).rejects.toThrow(/could not be read/);
  expect(close).toHaveBeenCalledTimes(1);
});

test("rejects when a frame cannot be read and closes the video", async () => {
  const { codec, frameAt, close } = fakeCodec({ duration: 4, width: 640, height: 480 });
  frameAt.mockRejectedValueOnce(new Error("seek"));
  await expect(extractVideoFrames(clip(), 4, codec)).rejects.toThrow(/could not be read/);
  expect(close).toHaveBeenCalledTimes(1);
});

test("rejects a frame over the server limit", async () => {
  const { codec } = fakeCodec({ duration: 4, width: 640, height: 480 }, maxImageBytes + 1);
  await expect(extractVideoFrames(clip(), 1, codec)).rejects.toThrow(/larger than 3.5 MB/);
});

// jsdom cannot decode a video or draw a canvas, so these tests drive the
// element events by hand and stub what the browser would provide.
function stubBrowser(options: { context?: boolean; blob?: boolean } = {}) {
  const { context = true, blob = true } = options;
  const created: { video?: HTMLVideoElement; canvas?: HTMLCanvasElement } = {};
  const drawImage = vi.fn();
  const load = vi.fn();
  const createElement = document.createElement.bind(document);
  vi.spyOn(document, "createElement").mockImplementation((tag: string) => {
    const element = createElement(tag);
    if (tag === "video") {
      const video = element as HTMLVideoElement;
      video.load = load;
      Object.defineProperty(video, "duration", { value: 8 });
      Object.defineProperty(video, "videoWidth", { value: 640 });
      Object.defineProperty(video, "videoHeight", { value: 480 });
      created.video = video;
    }
    if (tag === "canvas") {
      const canvas = element as HTMLCanvasElement;
      canvas.getContext = (() => (context ? { drawImage } : null)) as never;
      canvas.toBlob = (callback) =>
        callback(blob ? new Blob([new Uint8Array(5)], { type: "image/jpeg" }) : null);
      created.canvas = canvas;
    }
    return element;
  });
  vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:clip");
  const revokeObjectURL = vi.spyOn(URL, "revokeObjectURL").mockImplementation(() => {});
  return { created, drawImage, load, revokeObjectURL };
}

function video(created: { video?: HTMLVideoElement }): HTMLVideoElement {
  if (created.video === undefined) throw new Error("no video element");
  return created.video;
}

// Setting currentTime on a jsdom media element does nothing, so the seek
// outcome is fired from the setter.
function onSeek(element: HTMLVideoElement, outcome: "seeked" | "error") {
  Object.defineProperty(element, "currentTime", {
    set() {
      queueMicrotask(() => element.dispatchEvent(new Event(outcome)));
    },
  });
}

test("the browser codec reads the size and draws a frame as JPEG", async () => {
  const { created, drawImage, load, revokeObjectURL } = stubBrowser();
  try {
    const opening = browserVideoCodec.open(clip());
    const element = video(created);
    expect(element.muted).toBe(true);
    expect(element.src).toBe("blob:clip");
    element.onloadeddata?.(new Event("loadeddata"));
    const session = await opening;
    expect(session.info).toEqual({ duration: 8, width: 640, height: 480 });

    onSeek(element, "seeked");
    const frame = await session.frameAt(1, 320, 240);
    expect(frame.type).toBe("image/jpeg");
    expect(drawImage).toHaveBeenCalledWith(element, 0, 0, 320, 240);
    expect(created.canvas?.width).toBe(320);
    expect(created.canvas?.height).toBe(240);

    session.close();
    expect(element.hasAttribute("src")).toBe(false);
    expect(load).toHaveBeenCalled();
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:clip");
  } finally {
    vi.restoreAllMocks();
  }
});

test("the browser codec rejects and releases a video it cannot decode", async () => {
  const { created, revokeObjectURL } = stubBrowser();
  try {
    const opening = browserVideoCodec.open(clip());
    video(created).onerror?.(new Event("error"));
    await expect(opening).rejects.toThrow("could not decode the video");
    expect(revokeObjectURL).toHaveBeenCalledWith("blob:clip");
  } finally {
    vi.restoreAllMocks();
  }
});

test("the browser codec rejects a failed seek", async () => {
  const { created } = stubBrowser();
  try {
    const opening = browserVideoCodec.open(clip());
    const element = video(created);
    element.onloadeddata?.(new Event("loadeddata"));
    const session = await opening;
    onSeek(element, "error");
    await expect(session.frameAt(1, 320, 240)).rejects.toThrow("could not seek the video");
  } finally {
    vi.restoreAllMocks();
  }
});

test("the browser codec rejects a frame it cannot draw or encode", async () => {
  for (const [options, message] of [
    [{ context: false }, "no 2D canvas context"],
    [{ blob: false }, "could not encode the frame"],
  ] as const) {
    const { created } = stubBrowser(options);
    try {
      const opening = browserVideoCodec.open(clip());
      const element = video(created);
      element.onloadeddata?.(new Event("loadeddata"));
      const session = await opening;
      onSeek(element, "seeked");
      await expect(session.frameAt(1, 320, 240)).rejects.toThrow(message);
    } finally {
      vi.restoreAllMocks();
    }
  }
});
