// Generates the PWA icons as plain PNGs so no image dependency is needed.
// Run once with `node scripts/make-icons.mjs`; the output is committed.
import { deflateSync } from "node:zlib";
import { mkdirSync, writeFileSync } from "node:fs";

const BACKGROUND = [0x2f, 0x6f, 0xed, 0xff];
const GLYPH = [0xff, 0xff, 0xff, 0xff];

const crcTable = Array.from({ length: 256 }, (_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});

function crc32(buf) {
  let c = 0xffffffff;
  for (const byte of buf) c = crcTable[(c ^ byte) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

function chunk(type, data) {
  const head = Buffer.alloc(8);
  head.writeUInt32BE(data.length, 0);
  head.write(type, 4, "ascii");
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(Buffer.concat([head.subarray(4), data])), 0);
  return Buffer.concat([head, data, crc]);
}

// The glyph is a tag (fuda means "tag"): a rectangle with a punched hole,
// drawn inside a safe zone so the same shape works as a maskable icon.
function render(size, safe) {
  const rows = [];
  const half = (size * safe) / 2;
  const cx = size / 2;
  const cy = size / 2;
  const w = half * 0.62;
  const h = half * 0.9;
  const hole = half * 0.16;
  for (let y = 0; y < size; y++) {
    const row = Buffer.alloc(1 + size * 4);
    for (let x = 0; x < size; x++) {
      const inTag = Math.abs(x + 0.5 - cx) <= w && Math.abs(y + 0.5 - cy) <= h;
      const dx = x + 0.5 - cx;
      const dy = y + 0.5 - (cy - h + hole * 2.4);
      const inHole = dx * dx + dy * dy <= hole * hole;
      const px = inTag && !inHole ? GLYPH : BACKGROUND;
      Buffer.from(px).copy(row, 1 + x * 4);
    }
    rows.push(row);
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(size, 0);
  ihdr.writeUInt32BE(size, 4);
  ihdr[8] = 8;
  ihdr[9] = 6;
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk("IHDR", ihdr),
    chunk("IDAT", deflateSync(Buffer.concat(rows))),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

mkdirSync("public/icons", { recursive: true });
writeFileSync("public/icons/icon-192.png", render(192, 0.8));
writeFileSync("public/icons/icon-512.png", render(512, 0.8));
// Maskable icons may be cropped to a circle; the glyph stays within 60%.
writeFileSync("public/icons/maskable-512.png", render(512, 0.6));
