import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { renderApp } from "../../test/render";
import { marqueeKeyframes } from "../../lib/marquee";

// jsdom has no layout, so the title's widths are stubbed: the text is
// `scrollWidth` wide in a field `clientWidth` wide.
let scrollWidth = 0;
let clientWidth = 0;
const animate = vi.fn(() => ({ cancel: vi.fn() }));
const originalMatchMedia = window.matchMedia;

beforeEach(() => {
  scrollWidth = 0;
  clientWidth = 0;
  animate.mockClear();
  vi.spyOn(HTMLInputElement.prototype, "scrollWidth", "get").mockImplementation(() => scrollWidth);
  vi.spyOn(HTMLInputElement.prototype, "clientWidth", "get").mockImplementation(() => clientWidth);
  Reflect.set(Element.prototype, "animate", animate);
});

afterEach(() => {
  vi.restoreAllMocks();
  Reflect.deleteProperty(Element.prototype, "animate");
  if (originalMatchMedia === undefined) Reflect.deleteProperty(window, "matchMedia");
  else window.matchMedia = originalMatchMedia;
});

async function openDetail() {
  renderApp("/p/MOD/tasks/MOD-1");
  const detail = await screen.findByRole("region", { name: /^Task [A-Z]+-\d+$/ });
  const title = await within(detail).findByRole("textbox", { name: "Task title" });
  return { detail, title };
}

function marquee(detail: HTMLElement) {
  return detail.querySelector("[data-marquee]");
}

test("aTitleWiderThanTheFieldScrollsInAMarquee", async () => {
  scrollWidth = 900;
  clientWidth = 600;
  const { detail, title } = await openDetail();

  const shown = marquee(detail);
  expect(shown).not.toBeNull();
  expect(shown).toHaveAttribute("aria-hidden", "true");
  expect(shown).toHaveTextContent((title as HTMLInputElement).value);
  expect(animate).toHaveBeenCalledTimes(1);
  expect(animate.mock.calls[0]).toEqual([
    marqueeKeyframes(300),
    expect.objectContaining({ iterations: Infinity }),
  ]);
  // The field stays the one textbox the title is found and edited by.
  expect(within(detail).getByRole("textbox", { name: "Task title" })).toBe(title);
});

test("aTitleThatFitsDoesNotMove", async () => {
  scrollWidth = 600;
  clientWidth = 600;
  const { detail } = await openDetail();

  expect(marquee(detail)).toBeNull();
  expect(animate).not.toHaveBeenCalled();
});

test("focusingTheTitleStopsTheMarqueeAndBlurRestartsIt", async () => {
  const user = userEvent.setup();
  scrollWidth = 900;
  clientWidth = 600;
  const { detail, title } = await openDetail();
  const animation = animate.mock.results[0]?.value as { cancel: () => void };

  await user.click(title);
  expect(marquee(detail)).toBeNull();
  expect(animation.cancel).toHaveBeenCalled();

  await user.keyboard("{Escape}");
  expect(marquee(detail)).not.toBeNull();
});

test("reducedMotionLeavesTheTitleStill", async () => {
  window.matchMedia = ((query: string) =>
    ({
      media: query,
      matches: query.includes("prefers-reduced-motion"),
      addEventListener: () => {},
      removeEventListener: () => {},
    }) as unknown as MediaQueryList) as typeof window.matchMedia;
  scrollWidth = 900;
  clientWidth = 600;
  const { detail } = await openDetail();

  expect(marquee(detail)).toBeNull();
  expect(animate).not.toHaveBeenCalled();
});

test("theMarqueeHoldsAtBothEndsAndJumpsBack", () => {
  // Hold at the start, scroll, hold at the end, then the next round starts
  // from the beginning again.
  expect(marqueeKeyframes(80)).toEqual([
    { transform: "translateX(0px)", offset: 0 },
    { transform: "translateX(0px)", offset: 2 / 6 },
    { transform: "translateX(-80px)", offset: 4 / 6 },
    { transform: "translateX(-80px)", offset: 1 },
  ]);
});
