// A minimal Server-Sent Events parser. EventSource cannot send the bearer
// token, so the stream is read with fetch and its chunks are parsed here.

export type SSEFrame = { event: string; data: string };

export type SSEState = {
  // The unfinished last line of the previous chunk.
  buffer: string;
  event: string;
  data: string[];
};

export const initialSSEState: SSEState = { buffer: "", event: "", data: [] };

export function parseSSE(chunk: string, state: SSEState): { frames: SSEFrame[]; state: SSEState } {
  const frames: SSEFrame[] = [];
  let text = state.buffer + chunk;
  // A trailing \r may be the first half of a CRLF split across chunks; it
  // waits for the next chunk so the \n is not read as a second line end.
  let held = "";
  if (text.endsWith("\r")) {
    held = "\r";
    text = text.slice(0, -1);
  }
  const lines = text.split(/\r\n|\n|\r/);
  // A chunk may end inside a line, so the last piece waits as well.
  const buffer = lines.pop() ?? "";
  let event = state.event;
  let data = state.data;
  for (const line of lines) {
    if (line === "") {
      if (data.length > 0) frames.push({ event: event || "message", data: data.join("\n") });
      event = "";
      data = [];
    } else if (line.startsWith(":")) {
      // Comment, such as the server's keep-alive ping.
    } else {
      const colon = line.indexOf(":");
      const field = colon === -1 ? line : line.slice(0, colon);
      let value = colon === -1 ? "" : line.slice(colon + 1);
      if (value.startsWith(" ")) value = value.slice(1);
      if (field === "event") event = value;
      else if (field === "data") data = [...data, value];
    }
  }
  return { frames, state: { buffer: buffer + held, event, data } };
}
