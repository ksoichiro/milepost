import type { Page } from "@playwright/test";

export type Point = { x: number; y: number };

// Playwright can tap but not drag a finger, and page.mouse sends mouse pointer
// events, which never meet touch-action. CDP touch events are what Chromium
// gets from a real screen: the page sees touch and pointerType "touch".
export async function touchscreen(page: Page) {
  const cdp = await page.context().newCDPSession(page);
  let last: Point = { x: 0, y: 0 };
  const send = (type: "touchStart" | "touchMove" | "touchEnd", points: Point[]) =>
    cdp.send("Input.dispatchTouchEvent", { type, touchPoints: points });

  return {
    async down(at: Point): Promise<void> {
      last = at;
      await send("touchStart", [at]);
    },
    // Interpolates from the last point so the page sees a continuous gesture.
    async move(to: Point, steps = 1): Promise<void> {
      const from = last;
      for (let i = 1; i <= steps; i++) {
        last = {
          x: from.x + ((to.x - from.x) * i) / steps,
          y: from.y + ((to.y - from.y) * i) / steps,
        };
        await send("touchMove", [last]);
      }
    },
    async up(): Promise<void> {
      await send("touchEnd", []);
    },
  };
}

// Two fingers spread apart around a point until their distance has grown by
// `scale`. Input.synthesizePinchGesture would be shorter, but on Linux Chromium
// it leaves the page scale alone, while CDP touch points zoom on every platform.
export async function pinch(page: Page, at: Point, scale: number): Promise<void> {
  const cdp = await page.context().newCDPSession(page);
  const start = 40;
  const steps = 10;
  const fingers = (half: number) => [
    { x: at.x - half, y: at.y, id: 0 },
    { x: at.x + half, y: at.y, id: 1 },
  ];
  await cdp.send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: fingers(start) });
  for (let i = 1; i <= steps; i++) {
    const half = start + ((start * scale - start) * i) / steps;
    await cdp.send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: fingers(half) });
  }
  await cdp.send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  await cdp.detach();
}
