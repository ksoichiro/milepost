import { maxImageBytes } from "./downscaleImage";

// Neither Claude Code nor Codex can read a video, so a video attached to a
// message is turned into a few still frames in the browser and sent as
// ordinary images. The video itself is not stored.
export const acceptedVideoTypes = ["video/mp4", "video/webm"];

// How many frames one video becomes. A message holds 5 images and a task part
// 10, so a clip leaves room for a screenshot or two next to it.
export const videoFrameCount = 4;

// Frames are scaled to this long edge: enough to read UI or game text, and
// small enough that a JPEG stays far below the server's 3.5 MB limit.
export const frameEdge = 1280;
const frameQuality = 0.85;

export type VideoInfo = { duration: number; width: number; height: number };

// An opened video: its size and a way to read single frames.
export type VideoSession = {
  info: VideoInfo;
  // The frame shown at `time` seconds, scaled to width x height, as JPEG.
  frameAt(time: number, width: number, height: number): Promise<Blob>;
  close(): void;
};

// The browser calls behind a seam, as in downscaleImage: jsdom cannot decode a
// video or draw a canvas, so tests inject a fake.
export type VideoCodec = { open(file: File): Promise<VideoSession> };

export function isVideo(file: File): boolean {
  return acceptedVideoTypes.includes(file.type);
}

function seek(video: HTMLVideoElement, time: number): Promise<void> {
  return new Promise((resolve, reject) => {
    video.onseeked = () => resolve();
    video.onerror = () => reject(new Error("could not seek the video"));
    video.currentTime = time;
  });
}

function toJpeg(canvas: HTMLCanvasElement): Promise<Blob> {
  return new Promise((resolve, reject) =>
    canvas.toBlob(
      (blob) => (blob === null ? reject(new Error("could not encode the frame")) : resolve(blob)),
      "image/jpeg",
      frameQuality,
    ),
  );
}

export const browserVideoCodec: VideoCodec = {
  async open(file) {
    const url = URL.createObjectURL(file);
    const video = document.createElement("video");
    video.muted = true;
    video.preload = "auto";
    video.playsInline = true;
    const close = () => {
      video.removeAttribute("src");
      video.load();
      URL.revokeObjectURL(url);
    };
    try {
      await new Promise<void>((resolve, reject) => {
        video.onloadeddata = () => resolve();
        video.onerror = () => reject(new Error("could not decode the video"));
        video.src = url;
      });
    } catch (error) {
      close();
      throw error;
    }
    return {
      info: { duration: video.duration, width: video.videoWidth, height: video.videoHeight },
      async frameAt(time, width, height) {
        await seek(video, time);
        const canvas = document.createElement("canvas");
        canvas.width = width;
        canvas.height = height;
        const context = canvas.getContext("2d");
        // An empty canvas would encode as a valid blank frame and be sent as
        // if it were the owner's video.
        if (context === null) throw new Error("no 2D canvas context");
        context.drawImage(video, 0, 0, width, height);
        return await toJpeg(canvas);
      },
      close,
    };
  },
};

// The times to grab: the middle of `count` equal slices, so the first frame is
// not a black lead-in and the last is not the closing fade.
export function frameTimes(duration: number, count: number): number[] {
  return Array.from({ length: count }, (_, i) => (duration * (i + 0.5)) / count);
}

// Returns `count` JPEG frames of the video in time order, named after the
// video. Rejects with a message fit for the input box.
export async function extractVideoFrames(
  file: File,
  count: number,
  codec: VideoCodec = browserVideoCodec,
): Promise<File[]> {
  const unreadable = new Error(`${file.name} could not be read as a video`);
  let session: VideoSession;
  try {
    session = await codec.open(file);
  } catch {
    throw unreadable;
  }
  try {
    const { duration, width: sourceWidth, height: sourceHeight } = session.info;
    // A stream without a known length reports Infinity or NaN and cannot be
    // sampled at even steps.
    if (!Number.isFinite(duration) || duration <= 0 || sourceWidth <= 0 || sourceHeight <= 0) {
      throw unreadable;
    }
    const scale = Math.min(1, frameEdge / Math.max(sourceWidth, sourceHeight));
    const width = Math.max(1, Math.round(sourceWidth * scale));
    const height = Math.max(1, Math.round(sourceHeight * scale));
    const base = file.name.replace(/\.[^.]+$/, "");
    const frames: File[] = [];
    // One after another: seeks on one element cannot overlap.
    for (const [index, time] of frameTimes(duration, count).entries()) {
      let blob: Blob;
      try {
        blob = await session.frameAt(time, width, height);
      } catch {
        throw unreadable;
      }
      if (blob.size > maxImageBytes) throw new Error(`${file.name}: a frame is larger than 3.5 MB`);
      frames.push(new File([blob], `${base}-frame-${index + 1}.jpg`, { type: "image/jpeg" }));
    }
    return frames;
  } finally {
    session.close();
  }
}
