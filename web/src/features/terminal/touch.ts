import type { Terminal as XTerm } from "@xterm/xterm";

// xterm.js scrolls with the wheel only. Here what was printed follows the
// finger line by line. A program that fills the screen or asks for the mouse
// has nothing to scroll back to: it gets the wheel, one line at a time, which
// xterm.js turns into arrow keys or mouse reports.
export function scrollByTouch(element: HTMLElement, term: XTerm): () => void {
  let last: number | undefined;
  const start = (event: TouchEvent) => {
    last = event.touches.length === 1 ? event.touches[0]!.clientY : undefined;
  };
  const move = (event: TouchEvent) => {
    const touch = event.touches[0];
    if (last === undefined || touch === undefined) return;
    const screen = element.querySelector(".xterm-screen") ?? element;
    const line = screen.getBoundingClientRect().height / term.rows;
    if (!(line > 0)) return;
    const lines = Math.trunc((last - touch.clientY) / line);
    if (lines === 0) return;
    // What is left of a line counts for the next move.
    last -= lines * line;
    if (term.buffer.active.type === "normal" && term.modes.mouseTrackingMode === "none") {
      term.scrollLines(lines);
      return;
    }
    for (let i = 0; i < Math.abs(lines); i++) {
      screen.dispatchEvent(
        new WheelEvent("wheel", {
          deltaY: Math.sign(lines),
          deltaMode: WheelEvent.DOM_DELTA_LINE,
          clientX: touch.clientX,
          clientY: touch.clientY,
          bubbles: true,
          cancelable: true,
        }),
      );
    }
  };
  element.addEventListener("touchstart", start, { passive: true });
  element.addEventListener("touchmove", move, { passive: true });
  return () => {
    element.removeEventListener("touchstart", start);
    element.removeEventListener("touchmove", move);
  };
}
