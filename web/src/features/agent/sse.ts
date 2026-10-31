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
  const lines = (state.buffer + chunk).split(/\r\n|\n|\r/);
  // A chunk may end inside a line (or between the \r and \n of a CRLF), so the
  // last piece waits for the next chunk.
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
  return { frames, state: { buffer, event, data } };
}
