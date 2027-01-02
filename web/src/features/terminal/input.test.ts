import { expect, test, vi } from "vitest";
import { fromBase64, InputQueue, toBase64, type InputBody } from "./input";
import { arrowKey, withCtrl } from "./keys";

const bytes = (text: string) => new TextEncoder().encode(text);

function typed(body: InputBody): string {
  return "data" in body
    ? new TextDecoder().decode(fromBase64(body.data))
    : `${body.cols}x${body.rows}`;
}

test("base64KeepsEveryByte", () => {
  const all = Uint8Array.from({ length: 20_000 }, (_, i) => i % 256);
  expect(fromBase64(toBase64(all))).toEqual(all);
});

test("inputGoesInOrderAndOneRequestAtATime", async () => {
  const sent: string[] = [];
  const waiting: (() => void)[] = [];
  const queue = new InputQueue(
    (body) => {
      sent.push(typed(body));
      return new Promise((resolve) => waiting.push(resolve));
    },
    () => {},
  );
  queue.type(bytes("l"));
  queue.type(bytes("s"));
  queue.type(bytes("\r"));
  queue.resize(80, 24);
  queue.resize(100, 30);
  expect(sent).toEqual(["l"]);
  waiting.shift()?.();
  await vi.waitFor(() => expect(sent).toEqual(["l", "100x30"]));
  waiting.shift()?.();
  await vi.waitFor(() => expect(sent).toEqual(["l", "100x30", "s\r"]));
});

test("aLargePasteGoesInParts", async () => {
  const sizes: number[] = [];
  const queue = new InputQueue(
    (body) => {
      sizes.push(typed(body).length);
      return Promise.resolve();
    },
    () => {},
  );
  queue.type(bytes("x".repeat(150_000)));
  await vi.waitFor(() => expect(sizes).toEqual([65_536, 65_536, 18_928]));
});

test("whatFollowsALostPartIsNotSent", async () => {
  const sent: string[] = [];
  const failed = vi.fn();
  let refuse = true;
  const queue = new InputQueue((body) => {
    if (refuse) return Promise.reject(new Error("offline"));
    sent.push(typed(body));
    return Promise.resolve();
  }, failed);
  queue.type(bytes("rm -r "));
  queue.type(bytes("./x\r"));
  await vi.waitFor(() => expect(failed).toHaveBeenCalledOnce());
  refuse = false;
  queue.type(bytes("ls\r"));
  await vi.waitFor(() => expect(sent).toEqual(["ls\r"]));
});

test("ctrlAndArrowKeysSendWhatAKeyboardDoes", () => {
  expect(withCtrl("c")).toBe("\x03");
  expect(withCtrl("[")).toBe("\x1b");
  expect(withCtrl(" ")).toBe("\x00");
  expect(withCtrl("1")).toBe("1");
  expect(withCtrl("pasted")).toBe("pasted");
  expect(arrowKey("up", false, false)).toBe("\x1b[A");
  expect(arrowKey("up", true, false)).toBe("\x1bOA");
  expect(arrowKey("left", true, true)).toBe("\x1b[1;5D");
});
