// Drag and drop is for a mouse or pen. A touch screen scrolls with the same
// gesture, so it keeps the menu and keyboard ways of moving a task.
export function finePointer(): boolean {
  if (typeof window.matchMedia !== "function") return false;
  return window.matchMedia("(pointer: fine)").matches;
}
