import { expect, test, vi } from "vitest";
import { downscaleImage, maxImageBytes, type ImageCodec } from "./downscaleImage";

function fakeCodec(width: number, height: number, encodedSize = 100) {
  const encode = vi.fn(
    async (_file: File, _image: unknown, type: string) =>
      new Blob([new Uint8Array(encodedSize)], { type }),
  );
  const codec: ImageCodec = { decode: async () => ({ width, height }), encode };
  return { codec, encode };
}

function file(name: string, type: string, size = 10) {
  return new File([new Uint8Array(size)], name, { type });
}

test("downscales a 4000 px PNG to 2000 px", async () => {
  const { codec, encode } = fakeCodec(4000, 3000);
  const out = await downscaleImage(file("big.png", "image/png"), codec);
  expect(encode).toHaveBeenCalledWith(
    expect.anything(),
    { width: 2000, height: 1500 },
    "image/png",
    1,
  );
  expect(out.type).toBe("image/png");
  expect(out.name).toBe("big.png");
  expect(out.size).toBe(100);
});

test("re-encodes JPEG at quality 0.9", async () => {
  const { codec, encode } = fakeCodec(1000, 3000);
  await downscaleImage(file("tall.jpg", "image/jpeg"), codec);
  expect(encode).toHaveBeenCalledWith(
    expect.anything(),
    { width: 667, height: 2000 },
    "image/jpeg",
    0.9,
  );
});

test("leaves a small PNG alone", async () => {
  const { codec, encode } = fakeCodec(800, 600);
  const input = file("small.png", "image/png");
  expect(await downscaleImage(input, codec)).toBe(input);
  expect(encode).not.toHaveBeenCalled();
});

test("does not touch a GIF but refuses one over 3.5 MB", async () => {
  const { codec, encode } = fakeCodec(4000, 4000);
  const gif = file("a.gif", "image/gif");
  expect(await downscaleImage(gif, codec)).toBe(gif);
  await expect(
    downscaleImage(file("b.gif", "image/gif", maxImageBytes + 1), codec),
  ).rejects.toThrow(/larger than 3.5 MB/);
  expect(encode).not.toHaveBeenCalled();
});

test("refuses an image still over 3.5 MB after scaling", async () => {
  const { codec } = fakeCodec(4000, 4000, maxImageBytes + 1);
  await expect(downscaleImage(file("x.png", "image/png"), codec)).rejects.toThrow(
    /larger than 3.5 MB/,
  );
  await expect(downscaleImage(file("x.jpg", "image/jpeg"), codec)).rejects.toThrow(
    /larger than 3.5 MB/,
  );
});

// The PNG encode is too large, the JPEG encode fits.
function pngTooBigCodec(width: number, height: number, jpegSize: number) {
  const encode = vi.fn(
    async (_file: File, _image: unknown, type: string) =>
      new Blob([new Uint8Array(type === "image/png" ? maxImageBytes + 1 : jpegSize)], { type }),
  );
  const codec: ImageCodec = { decode: async () => ({ width, height }), encode };
  return { codec, encode };
}

test("re-encodes a PNG over 3.5 MB after scaling as JPEG", async () => {
  const { codec, encode } = pngTooBigCodec(4000, 3000, 500);
  const out = await downscaleImage(file("shot.png", "image/png"), codec);
  expect(encode).toHaveBeenLastCalledWith(
    expect.anything(),
    { width: 2000, height: 1500 },
    "image/jpeg",
    0.9,
  );
  expect(out.type).toBe("image/jpeg");
  expect(out.name).toBe("shot.jpg");
  expect(out.size).toBe(500);
});

test("re-encodes an original PNG of 2000 px or less over 3.5 MB as JPEG", async () => {
  const { codec, encode } = pngTooBigCodec(1500, 1000, 500);
  const out = await downscaleImage(file("big.png", "image/png", maxImageBytes + 1), codec);
  expect(encode).toHaveBeenCalledTimes(1);
  expect(encode).toHaveBeenCalledWith(
    expect.anything(),
    { width: 1500, height: 1000 },
    "image/jpeg",
    0.9,
  );
  expect(out.name).toBe("big.jpg");
});

test("refuses a PNG still over 3.5 MB as JPEG", async () => {
  const { codec } = pngTooBigCodec(1500, 1000, maxImageBytes + 1);
  await expect(
    downscaleImage(file("big.png", "image/png", maxImageBytes + 1), codec),
  ).rejects.toThrow(/larger than 3.5 MB/);
});

test("refuses a text file", async () => {
  const { codec } = fakeCodec(1, 1);
  await expect(downscaleImage(file("a.txt", "text/plain"), codec)).rejects.toThrow(/not a PNG/);
});
