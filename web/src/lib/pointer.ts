// A mouse or pen drags a task by its whole row. A touch screen scrolls with
// the same gesture, so there a task is dragged by its grip only.
export function finePointer(): boolean {
  if (typeof window.matchMedia !== "function") return false;
  return window.matchMedia("(pointer: fine)").matches;
}
