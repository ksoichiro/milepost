export const maxImageBytes = 3_670_016; // 3.5 MB, the server's raw limit
export const maxImageEdge = 2000;
export const acceptedImageTypes = ["image/png", "image/jpeg", "image/gif", "image/webp"];

const lossyQuality = 0.9;

export type DecodedImage = { width: number; height: number };

// The browser calls behind a seam: jsdom has neither createImageBitmap nor a
// canvas, so tests inject a fake and the real one is only exercised in a
// browser.
export type ImageCodec = {
  decode(file: File): Promise<DecodedImage>;
  encode(file: File, image: DecodedImage, type: string, quality: number): Promise<Blob>;
};

type Context2D = CanvasRenderingContext2D | OffscreenCanvasRenderingContext2D;

// Draws the bitmap for encoding. JPEG has no alpha, and a canvas starts
// transparent black, so a transparent PNG would come out black without a white
// ground. A missing context is an error: an empty canvas would encode as a
// valid blank image and be sent as if it were the owner's file.
function paint(
  context: Context2D | null,
  bitmap: ImageBitmap,
  type: string,
  width: number,
  height: number,
) {
  if (context === null) throw new Error("no 2D canvas context");
  if (type === "image/jpeg") {
    context.fillStyle = "#fff";
    context.fillRect(0, 0, width, height);
  }
  context.drawImage(bitmap, 0, 0);
}

export const browserCodec: ImageCodec = {
  async decode(file) {
    const bitmap = await createImageBitmap(file);
    const { width, height } = bitmap;
    bitmap.close();
    return { width, height };
  },
  async encode(file, { width, height }, type, quality) {
    const bitmap = await createImageBitmap(file, {
      resizeWidth: width,
      resizeHeight: height,
      resizeQuality: "high",
    });
    try {
      if (typeof OffscreenCanvas !== "undefined") {
        const canvas = new OffscreenCanvas(width, height);
        paint(canvas.getContext("2d"), bitmap, type, width, height);
        return await canvas.convertToBlob({ type, quality });
      }
      const canvas = document.createElement("canvas");
      canvas.width = width;
      canvas.height = height;
      paint(canvas.getContext("2d"), bitmap, type, width, height);
      return await new Promise<Blob>((resolve, reject) =>
        canvas.toBlob(
          (blob) =>
            blob === null ? reject(new Error("could not encode the image")) : resolve(blob),
          type,
          quality,
        ),
      );
    } finally {
      bitmap.close();
    }
  },
};

function tooLarge(file: File): Error {
  return new Error(`${file.name} is larger than 3.5 MB`);
}

// Returns the file to upload: scaled when its long edge is over 2000 px,
// otherwise the file itself. Rejects with a message fit for the input box.
export async function downscaleImage(file: File, codec: ImageCodec = browserCodec): Promise<File> {
  if (!acceptedImageTypes.includes(file.type)) {
    throw new Error(`${file.name} is not a PNG, JPEG, GIF or WebP image`);
  }
  // A GIF may be animated and a canvas would keep only one frame. An animated
  // WebP is the same, so it is sent as it is too.
  if (file.type === "image/gif" || (await isAnimatedWebp(file))) {
    if (file.size > maxImageBytes) throw tooLarge(file);
    return file;
  }
  let image: DecodedImage;
  try {
    image = await codec.decode(file);
  } catch {
    throw new Error(`${file.name} could not be read as an image`);
  }
  const longEdge = Math.max(image.width, image.height);
  if (longEdge <= maxImageEdge) {
    if (file.size > maxImageBytes) return await pngAsJpeg(file, image, codec);
    return file;
  }
  const scale = maxImageEdge / longEdge;
  const target = {
    width: Math.max(1, Math.round(image.width * scale)),
    height: Math.max(1, Math.round(image.height * scale)),
  };
  let blob: Blob;
  try {
    blob = await codec.encode(
      file,
      target,
      file.type,
      file.type === "image/png" ? 1 : lossyQuality,
    );
  } catch {
    throw new Error(`${file.name} could not be scaled down`);
  }
  if (blob.size > maxImageBytes) return await pngAsJpeg(file, target, codec);
  // The browser may have encoded another type than asked (Safari has no WebP
  // encoder and answers PNG), and the declared type must match the bytes.
  return new File([blob], file.name, { type: blob.type || file.type });
}

// A WebP is animated when its first chunk is VP8X with the animation flag
// (bit 1 of the flags byte) set.
async function isAnimatedWebp(file: File): Promise<boolean> {
  if (file.type !== "image/webp") return false;
  const head = new Uint8Array(await file.slice(0, 21).arrayBuffer());
  const ascii = (from: number, to: number) => String.fromCharCode(...head.slice(from, to));
  return (
    head.length === 21 &&
    ascii(0, 4) === "RIFF" &&
    ascii(8, 12) === "WEBP" &&
    ascii(12, 16) === "VP8X" &&
    ((head[20] ?? 0) & 0x02) !== 0
  );
}

// A screenshot PNG can be several MB. Re-encoding it once as JPEG (losing
// transparency) is better than refusing the owner's screenshot. Anything else
// over the limit is refused as before.
async function pngAsJpeg(file: File, size: DecodedImage, codec: ImageCodec): Promise<File> {
  if (file.type !== "image/png") throw tooLarge(file);
  let blob: Blob;
  try {
    blob = await codec.encode(file, size, "image/jpeg", lossyQuality);
  } catch {
    throw tooLarge(file);
  }
  if (blob.size > maxImageBytes) throw tooLarge(file);
  return new File([blob], file.name.replace(/\.png$/i, "") + ".jpg", { type: "image/jpeg" });
}
