export type ArrowKey = "up" | "down" | "left" | "right";

const arrows: Record<ArrowKey, string> = { up: "A", down: "B", right: "C", left: "D" };

// application: the program asked for the other form of the arrow keys, as vim
// and less do.
export function arrowKey(key: ArrowKey, application: boolean, ctrl: boolean): string {
  if (ctrl) return `\x1b[1;5${arrows[key]}`;
  return `\x1b${application ? "O" : "["}${arrows[key]}`;
}

// What Ctrl and the key send. Keys without such a code are sent as they are.
export function withCtrl(data: string): string {
  if (data.length !== 1) return data;
  const code = data.toUpperCase().charCodeAt(0);
  if (data === " ") return "\x00";
  return code >= 0x40 && code <= 0x5f ? String.fromCharCode(code & 0x1f) : data;
}
