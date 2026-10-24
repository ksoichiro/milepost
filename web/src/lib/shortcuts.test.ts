import { afterEach, expect, test, vi } from "vitest";
import { chordTimeoutMs, createShortcutRegistry, isTypingTarget, type Binding } from "./shortcuts";

type Registry = ReturnType<typeof createShortcutRegistry>;

// Dispatching through the DOM gives the event a real target, which the
// typing-target check reads.
function press(
  registry: Registry,
  key: string,
  init: KeyboardEventInit = {},
  target: Element = document.body,
): KeyboardEvent {
  const event = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init });
  const listener = (e: Event) => registry.handle(e as KeyboardEvent);
  window.addEventListener("keydown", listener);
  target.dispatchEvent(event);
  window.removeEventListener("keydown", listener);
  return event;
}

function binding(keys: string, when?: Binding["when"]) {
  const handler = vi.fn();
  return { keys, handler, ...(when && { when }) };
}

afterEach(() => {
  vi.useRealTimers();
  document.body.innerHTML = "";
});

test("singleKey", () => {
  const registry = createShortcutRegistry({ isMac: true });
  const j = binding("j");
  const question = binding("?");
  const down = binding("arrowdown");
  registry.push([j, question, down]);

  const event = press(registry, "j");
  expect(j.handler).toHaveBeenCalledTimes(1);
  expect(event.defaultPrevented).toBe(true);

  // A shifted symbol is matched by the character it produces.
  press(registry, "?", { shiftKey: true });
  expect(question.handler).toHaveBeenCalledTimes(1);
  press(registry, "ArrowDown");
  expect(down.handler).toHaveBeenCalledTimes(1);

  // Modifiers the binding does not name keep it from firing.
  press(registry, "j", { ctrlKey: true });
  press(registry, "j", { metaKey: true });
  press(registry, "J", { shiftKey: true });
  expect(j.handler).toHaveBeenCalledTimes(1);

  // A key some component already handled is left alone.
  const handled = new KeyboardEvent("keydown", { key: "j", cancelable: true });
  handled.preventDefault();
  registry.handle(handled);
  expect(j.handler).toHaveBeenCalledTimes(1);
});

test("modifierCombo", () => {
  const mac = createShortcutRegistry({ isMac: true });
  const macK = binding("mod+k");
  const shiftY = binding("shift+y");
  const altUp = binding("alt+arrowup");
  mac.push([macK, shiftY, altUp]);

  press(mac, "k", { ctrlKey: true });
  expect(macK.handler).not.toHaveBeenCalled();
  press(mac, "k", { metaKey: true });
  expect(macK.handler).toHaveBeenCalledTimes(1);

  press(mac, "Y", { shiftKey: true });
  press(mac, "y", { shiftKey: true });
  expect(shiftY.handler).toHaveBeenCalledTimes(2);
  press(mac, "y");
  expect(shiftY.handler).toHaveBeenCalledTimes(2);

  press(mac, "ArrowUp", { altKey: true });
  expect(altUp.handler).toHaveBeenCalledTimes(1);
  press(mac, "ArrowUp", { altKey: true, shiftKey: true });
  expect(altUp.handler).toHaveBeenCalledTimes(1);

  const other = createShortcutRegistry({ isMac: false });
  const otherK = binding("mod+k");
  other.push([otherK]);
  press(other, "k", { metaKey: true });
  expect(otherK.handler).not.toHaveBeenCalled();
  press(other, "k", { ctrlKey: true });
  expect(otherK.handler).toHaveBeenCalledTimes(1);
});

test("chordWithinTimeout", () => {
  vi.useFakeTimers();
  const registry = createShortcutRegistry({ isMac: true });
  const gp = binding("g p");
  const gs = binding("g s");
  const p = binding("p");
  registry.push([gp, gs, p]);

  expect(press(registry, "g").defaultPrevented).toBe(true);
  vi.advanceTimersByTime(chordTimeoutMs - 100);
  press(registry, "p");
  expect(gp.handler).toHaveBeenCalledTimes(1);
  // The chord's second key does not also act as its own shortcut.
  expect(p.handler).not.toHaveBeenCalled();

  press(registry, "g");
  press(registry, "Shift");
  press(registry, "s");
  expect(gs.handler).toHaveBeenCalledTimes(1);

  // Any other key cancels the pending chord.
  press(registry, "g");
  press(registry, "x");
  press(registry, "p");
  expect(gp.handler).toHaveBeenCalledTimes(1);
  expect(p.handler).toHaveBeenCalledTimes(1);
});

test("chordExpires", () => {
  vi.useFakeTimers();
  const registry = createShortcutRegistry({ isMac: true });
  const gp = binding("g p");
  const p = binding("p");
  registry.push([gp, p]);

  press(registry, "g");
  vi.advanceTimersByTime(chordTimeoutMs + 1);
  press(registry, "p");

  expect(gp.handler).not.toHaveBeenCalled();
  expect(p.handler).toHaveBeenCalledTimes(1);
});

test("topScopeWins", () => {
  const registry = createShortcutRegistry({ isMac: true });
  const lowJ = binding("j");
  const lowHelp = binding("?", "global");
  const lowK = binding("k");
  registry.push([lowJ, lowHelp, lowK]);
  const highJ = binding("j");
  const highHelp = binding("?");
  const pop = registry.push([highJ]);

  press(registry, "j");
  expect(highJ.handler).toHaveBeenCalledTimes(1);
  expect(lowJ.handler).not.toHaveBeenCalled();
  // A lower scope's own keys are shadowed by the scope above it, its global
  // keys are not.
  press(registry, "k");
  expect(lowK.handler).not.toHaveBeenCalled();
  press(registry, "?", { shiftKey: true });
  expect(lowHelp.handler).toHaveBeenCalledTimes(1);

  // A scope above that binds the key consumes it, global or not.
  const popHelp = registry.push([highHelp]);
  press(registry, "?", { shiftKey: true });
  expect(highHelp.handler).toHaveBeenCalledTimes(1);
  expect(lowHelp.handler).toHaveBeenCalledTimes(1);
  popHelp();

  pop();
  press(registry, "j");
  press(registry, "k");
  expect(lowJ.handler).toHaveBeenCalledTimes(1);
  expect(lowK.handler).toHaveBeenCalledTimes(1);
});

test("typingTargetSuppressesAllButEscape", () => {
  document.body.innerHTML = `
    <input id="text" />
    <input id="check" type="checkbox" />
    <textarea id="area"></textarea>
    <select id="choice"><option>a</option></select>
    <div id="editable" contenteditable="true"></div>
    <div role="dialog"><button id="inDialog">x</button></div>
    <div data-popover-open><span id="inPopover">x</span></div>
    <button id="plain">x</button>
  `;
  const byId = (id: string) => document.getElementById(id) as Element;
  for (const id of ["text", "area", "choice", "editable", "inDialog", "inPopover"]) {
    expect(isTypingTarget(byId(id)), id).toBe(true);
  }
  expect(isTypingTarget(byId("plain"))).toBe(false);
  expect(isTypingTarget(byId("check"))).toBe(false);
  expect(isTypingTarget(null)).toBe(false);

  const registry = createShortcutRegistry({ isMac: true });
  const j = binding("j");
  const escape = binding("escape");
  registry.push([j, escape]);

  press(registry, "j", {}, byId("text"));
  expect(j.handler).not.toHaveBeenCalled();
  press(registry, "Escape", {}, byId("text"));
  expect(escape.handler).toHaveBeenCalledTimes(1);
  press(registry, "j", {}, byId("plain"));
  expect(j.handler).toHaveBeenCalledTimes(1);

  // Enter on a button is the button's, so the list's Enter stays out of it.
  const enter = binding("enter");
  registry.push([enter]);
  const onButton = press(registry, "Enter", {}, byId("plain"));
  expect(enter.handler).not.toHaveBeenCalled();
  expect(onButton.defaultPrevented).toBe(false);
  press(registry, "Enter");
  expect(enter.handler).toHaveBeenCalledTimes(1);
});

test("capsLockDoesNotAddShift", () => {
  const registry = createShortcutRegistry({ isMac: true });
  const j = binding("j");
  const shiftJ = binding("shift+j");
  registry.push([j, shiftJ]);

  // With Caps Lock on, the browser reports "J" although Shift is not held.
  press(registry, "J");

  expect(j.handler).toHaveBeenCalledTimes(1);
  expect(shiftJ.handler).not.toHaveBeenCalled();
});
