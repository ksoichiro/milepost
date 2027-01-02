import { api } from "../../api/client";

// Less than the server takes at once (256 KiB), so a large paste goes in parts.
const maxBytes = 64 << 10;

export type InputBody = { data: string } | { cols: number; rows: number };

export function toBase64(bytes: Uint8Array): string {
  let text = "";
  // In parts, since a call takes only so many arguments.
  for (let i = 0; i < bytes.length; i += 8192) {
    text += String.fromCharCode(...bytes.subarray(i, i + 8192));
  }
  return btoa(text);
}

export function fromBase64(text: string): Uint8Array {
  return Uint8Array.from(atob(text), (char) => char.charCodeAt(0));
}

export async function sendInput(id: string, body: InputBody): Promise<void> {
  await api.POST("/api/v1/terminals/{id}/input", { params: { path: { id } }, body });
}

// Sends one request at a time, since two at once may arrive in the other order.
// What is typed meanwhile goes together in the next one.
export class InputQueue {
  private typed: number[] = [];
  private size: { cols: number; rows: number } | undefined;
  private busy = false;
  private readonly send: (body: InputBody) => Promise<void>;
  private readonly failed: (error: unknown) => void;

  constructor(send: (body: InputBody) => Promise<void>, failed: (error: unknown) => void) {
    this.send = send;
    this.failed = failed;
  }

  type(bytes: Uint8Array): void {
    for (const byte of bytes) this.typed.push(byte);
    void this.run();
  }

  resize(cols: number, rows: number): void {
    this.size = { cols, rows };
    void this.run();
  }

  private next(): InputBody | undefined {
    if (this.size !== undefined) {
      const size = this.size;
      this.size = undefined;
      return size;
    }
    if (this.typed.length === 0) return undefined;
    return { data: toBase64(Uint8Array.from(this.typed.splice(0, maxBytes))) };
  }

  private async run(): Promise<void> {
    if (this.busy) return;
    this.busy = true;
    for (let body = this.next(); body !== undefined; body = this.next()) {
      try {
        await this.send(body);
      } catch (error) {
        // The rest would run without its beginning, so it goes too.
        this.typed = [];
        this.failed(error);
      }
    }
    this.busy = false;
  }
}
