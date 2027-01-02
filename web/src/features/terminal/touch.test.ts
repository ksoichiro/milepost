import type { Terminal as XTerm } from "@xterm/xterm";
import { expect, test } from "vitest";
import { scrollByTouch } from "./touch";

function touch(type: string, ...ys: number[]): Event {
  const event = new Event(type, { bubbles: true });
  return Object.assign(event, { touches: ys.map((clientY) => ({ clientX: 5, clientY })) });
}

// A screen of 10 lines, 20 pixels each.
function setup(buffer: "normal" | "alternate", mouse = "none") {
  const element = document.createElement("div");
  element.innerHTML = '<div class="xterm-screen"></div>';
  const screen = element.firstElementChild!;
  screen.getBoundingClientRect = () => ({ height: 200 }) as DOMRect;
  const scrolled: number[] = [];
  const wheel: number[] = [];
  screen.addEventListener("wheel", (event) => wheel.push((event as WheelEvent).deltaY));
  const term = {
    rows: 10,
    buffer: { active: { type: buffer } },
    modes: { mouseTrackingMode: mouse },
    scrollLines: (lines: number) => scrolled.push(lines),
  } as unknown as XTerm;
  return { screen, scrolled, wheel, stop: scrollByTouch(element, term) };
}

test("what was printed follows one finger, line by line", () => {
  const { screen, scrolled, wheel, stop } = setup("normal");
  screen.dispatchEvent(touch("touchstart", 100));
  screen.dispatchEvent(touch("touchmove", 115));
  expect(scrolled).toEqual([]);
  screen.dispatchEvent(touch("touchmove", 150));
  screen.dispatchEvent(touch("touchmove", 110));
  expect(scrolled).toEqual([-2, 1]);
  expect(wheel).toEqual([]);

  screen.dispatchEvent(touch("touchstart", 100, 200));
  screen.dispatchEvent(touch("touchmove", 160, 260));
  stop();
  screen.dispatchEvent(touch("touchstart", 100));
  screen.dispatchEvent(touch("touchmove", 160));
  expect(scrolled).toHaveLength(2);
});

test("a program that fills the screen or reads the mouse gets the wheel", () => {
  for (const { screen, scrolled, wheel } of [setup("alternate"), setup("normal", "vt200")]) {
    screen.dispatchEvent(touch("touchstart", 100));
    screen.dispatchEvent(touch("touchmove", 145));
    expect(wheel).toEqual([-1, -1]);
    expect(scrolled).toEqual([]);
  }
});
