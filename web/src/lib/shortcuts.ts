// The keyboard layer without React: matching keys to bindings, chords, and a
// stack of scopes so that whatever is on top (a popover, a dialog) shadows
// the list underneath it.

export type Binding = {
  // Lowercase: "j", "?", "arrowdown", "shift+y", "alt+arrowup", "mod+k", or a
  // chord of two strokes such as "g p". mod is Meta on macOS, Ctrl elsewhere.
  keys: string;
  // "global" bindings still fire from a scope that is not on top, as long as
  // no scope above binds the key. "list" and "detail" document where a
  // binding belongs and behave like no value.
  when?: "list" | "detail" | "global";
  handler(e: KeyboardEvent): void;
};

// A function scope is read on every key, so its bindings can change without
// the scope leaving its place in the stack.
export type Scope = readonly Binding[] | (() => readonly Binding[]);

export type ShortcutRegistry = {
  push(scope: Scope): () => void;
  handle(e: KeyboardEvent): void;
};

export const chordTimeoutMs = 800;

type Stroke = { key: string; mod: boolean; alt: boolean; shift: boolean };

const modifierKeys = new Set(["shift", "control", "alt", "meta", "os", "altgraph", "capslock"]);

// Fields that take text; a checkbox or a button only takes a press, so list
// keys keep working after one of those is clicked.
const typingSelector = [
  'input:not([type="checkbox"]):not([type="radio"]):not([type="button"]):not([type="submit"]):not([type="reset"])',
  "textarea",
  "select",
  '[contenteditable=""]',
  '[contenteditable="true"]',
  '[role="dialog"]',
  "[data-popover-open]",
].join(", ");

const activatableSelector = 'button, a[href], summary, [role="button"], [role="link"]';

export function isTypingTarget(el: Element | null): boolean {
  return el !== null && el.closest(typingSelector) !== null;
}

export function isMacPlatform(): boolean {
  if (typeof navigator === "undefined") return false;
  const data = (navigator as Navigator & { userAgentData?: { platform?: string } }).userAgentData;
  return /mac|iphone|ipad|ipod/i.test(data?.platform ?? navigator.platform ?? "");
}

function parseStroke(text: string): Stroke {
  const parts = text.split("+");
  const key = parts.pop() ?? "";
  return {
    key,
    mod: parts.includes("mod"),
    alt: parts.includes("alt"),
    shift: parts.includes("shift"),
  };
}

function parseKeys(keys: string): Stroke[] {
  return keys.trim().split(/\s+/).map(parseStroke);
}

function isLetter(key: string): boolean {
  return key.length === 1 && key.toLowerCase() !== key.toUpperCase();
}

// Returns null when the event cannot match any binding: a stray Ctrl on macOS
// (or Meta elsewhere) belongs to the system or the browser, not to us.
function strokeOf(event: KeyboardEvent, isMac: boolean): Stroke | null {
  if (isMac ? event.ctrlKey : event.metaKey) return null;
  const raw = event.key;
  const key = raw.toLowerCase();
  // A shifted symbol is already its own character ("?" is shift+/), so only
  // letters and named keys carry shift as a modifier. The flag decides, not
  // the case of the key: Caps Lock upper-cases a letter without Shift.
  const symbol = raw.length === 1 && !isLetter(raw);
  return {
    key,
    mod: isMac ? event.metaKey : event.ctrlKey,
    alt: event.altKey,
    shift: symbol ? false : event.shiftKey,
  };
}

function same(a: Stroke | undefined, b: Stroke): boolean {
  return (
    a !== undefined && a.key === b.key && a.mod === b.mod && a.alt === b.alt && a.shift === b.shift
  );
}

type Candidate = { binding: Binding; strokes: Stroke[] };

export function createShortcutRegistry(opts: { isMac?: boolean } = {}): ShortcutRegistry {
  const isMac = opts.isMac ?? isMacPlatform();
  const stack: { scope: Scope }[] = [];
  let pending: { stroke: Stroke; at: number } | null = null;

  // Bindings in the order they are tried: the top scope in full, then only
  // the global ones of each scope below it.
  function candidates(): Candidate[] {
    const out: Candidate[] = [];
    for (let i = stack.length - 1; i >= 0; i--) {
      const entry = stack[i];
      if (!entry) continue;
      const bindings = typeof entry.scope === "function" ? entry.scope() : entry.scope;
      for (const binding of bindings) {
        if (i === stack.length - 1 || binding.when === "global") {
          out.push({ binding, strokes: parseKeys(binding.keys) });
        }
      }
    }
    return out;
  }

  function fire(binding: Binding, event: KeyboardEvent) {
    event.preventDefault();
    binding.handler(event);
  }

  return {
    push(scope) {
      const entry = { scope };
      stack.push(entry);
      return () => {
        const index = stack.indexOf(entry);
        if (index !== -1) stack.splice(index, 1);
      };
    },

    handle(event) {
      // A key that a component already acted on (a row's Enter, a dialog's
      // Escape) is not handled a second time; an IME composition is text.
      if (event.defaultPrevented || event.isComposing) return;
      if (modifierKeys.has(event.key.toLowerCase())) return;
      const chord = pending;
      pending = null;
      const target = event.target instanceof Element ? event.target : null;
      if (isTypingTarget(target) && event.key !== "Escape") return;
      // Enter on a button or a link is that control's own activation.
      if (event.key === "Enter" && target?.closest(activatableSelector)) return;
      const stroke = strokeOf(event, isMac);
      if (stroke === null) return;
      const all = candidates();

      if (chord !== null && Date.now() - chord.at <= chordTimeoutMs) {
        // The second stroke belongs to the chord either way: it completes
        // one or cancels it, but never fires a single-key binding.
        const match = all.find(
          ({ strokes }) =>
            strokes.length === 2 && same(strokes[0], chord.stroke) && same(strokes[1], stroke),
        );
        if (match) fire(match.binding, event);
        return;
      }

      if (all.some(({ strokes }) => strokes.length === 2 && same(strokes[0], stroke))) {
        event.preventDefault();
        pending = { stroke, at: Date.now() };
        return;
      }

      const match = all.find(({ strokes }) => strokes.length === 1 && same(strokes[0], stroke));
      if (match) fire(match.binding, event);
    },
  };
}
