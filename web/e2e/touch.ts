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

// Two fingers spreading apart around a point, by scaleFactor. CDP's
// Input.synthesizePinchGesture with gestureSourceType "touch" does nothing in
// Linux Chromium (the page stays at scale 1), so the fingers are sent as touch
// events, which zoom the page the same way on every platform. A narrow spread
// (a final half gap near 50px) stays under Chromium's pinch slop and the page
// does not zoom, so the fingers start wide.
export async function pinch(
  page: Page,
  at: Point,
  scaleFactor: number,
  { startHalfGap = 40, steps = 20 } = {},
): Promise<void> {
  const cdp = await page.context().newCDPSession(page);
  const send = (type: "touchStart" | "touchMove" | "touchEnd", half: number) =>
    cdp.send("Input.dispatchTouchEvent", {
      type,
      touchPoints:
        type === "touchEnd"
          ? []
          : [
              { x: at.x - half, y: at.y, id: 0 },
              { x: at.x + half, y: at.y, id: 1 },
            ],
    });
  const endHalfGap = startHalfGap * scaleFactor;
  await send("touchStart", startHalfGap);
  for (let i = 1; i <= steps; i++) {
    await send("touchMove", startHalfGap + ((endHalfGap - startHalfGap) * i) / steps);
    // Gives the compositor a frame to see each step, or the gesture is lost.
    await page.waitForTimeout(16);
  }
  await send("touchEnd", endHalfGap);
  await cdp.detach();
}
