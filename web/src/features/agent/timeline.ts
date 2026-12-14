import type { AgentEvent } from "../../api/types";
import { toolFilePath, toolSummary } from "./toolSummary";

export type TimelineItem =
  | {
      kind: "owner";
      key: string;
      seq: number;
      at?: string;
      text: string;
      images: ImageRef[];
    }
  | { kind: "text"; key: string; seq: number; at?: string; text: string }
  | {
      kind: "tool";
      key: string;
      seq: number;
      at?: string;
      id: string;
      name: string;
      summary: string;
      // The worktree file the call names, relative to the worktree.
      filePath?: string;
      input: unknown;
      result?: string;
      // Images the result carries (the Read tool on a PNG, for one).
      resultImages: ImageRef[];
      isError: boolean;
      children: TimelineItem[];
    }
  | {
      kind: "card";
      key: string;
      seq: number;
      at?: string;
      requestId: string;
      toolName: string;
      input: unknown;
      answer?: { behavior: string; text: string };
      pending: boolean;
      // Claude ran the tool without waiting for the owner (auto mode).
      selfResolved?: boolean;
    }
  | { kind: "turn"; key: string; seq: number; at?: string; durationMs: number; error?: string }
  | { kind: "system"; key: string; seq: number; at?: string; text: string }
  | { kind: "image"; key: string; id: string; mediaType: string }
  // A "!" command the owner ran in the worktree from the message box.
  | {
      kind: "shell";
      key: string;
      seq: number;
      at?: string;
      command: string;
      output: string;
      exitCode: number;
      durationMs: number;
      timedOut: boolean;
    };

export type ImageRef = { id: string; mediaType: string };

type Rec = Record<string, unknown>;
type ToolItem = Extract<TimelineItem, { kind: "tool" }>;

function rec(value: unknown): Rec | undefined {
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as Rec)
    : undefined;
}

function blocks(payload: Rec): Rec[] {
  const content = rec(payload.message)?.content;
  return Array.isArray(content) ? content.map(rec).filter((b): b is Rec => b !== undefined) : [];
}

function textOf(content: unknown): string {
  if (typeof content === "string") return content;
  if (!Array.isArray(content)) return "";
  return content
    .map((b) => (typeof b === "string" ? b : ((rec(b)?.text as string | undefined) ?? "")))
    .filter((t) => t !== "")
    .join("\n");
}

// The reference the server stored in place of the bytes. A base64 block
// (rows from before images were kept) has no id and shows nothing.
function imageRef(block: Rec): ImageRef | undefined {
  if (block.type !== "image") return undefined;
  const source = rec(block.source);
  if (source?.type !== "milepost_ref" || typeof source.id !== "string") return undefined;
  return {
    id: source.id,
    mediaType: typeof source.media_type === "string" ? source.media_type : "",
  };
}

function ownerText(payload: Rec): string {
  return textOf(rec(payload.message)?.content);
}

type Answer = { behavior: string; text: string };

// The answers the owner gave to control requests, by request ID, each with its
// seq in event order. The host stores the line it wrote to claude's stdin.
function collectAnswers(events: AgentEvent[]): Map<string, { seq: number; answer: Answer }[]> {
  const answers = new Map<string, { seq: number; answer: Answer }[]>();
  for (const event of events) {
    if (event.source !== "owner" || event.type !== "control_response") continue;
    const inner = rec(rec(event.payload)?.response);
    const requestId = inner?.request_id;
    const body = rec(inner?.response);
    if (typeof requestId !== "string" || body === undefined) continue;
    const behavior = typeof body.behavior === "string" ? body.behavior : "";
    let text = "";
    if (behavior === "deny") text = typeof body.message === "string" ? body.message : "";
    else {
      const given = rec(rec(body.updatedInput)?.answers);
      if (given !== undefined) text = Object.values(given).map(String).join(", ");
    }
    const list = answers.get(requestId) ?? [];
    list.push({ seq: event.seq, answer: { behavior, text } });
    answers.set(requestId, list);
  }
  return answers;
}

function hostText(event: AgentEvent): string | undefined {
  const payload = rec(event.payload) ?? {};
  switch (event.type) {
    case "host/start": {
      const argv = payload.argv;
      // Events stored before the host sent "resume" only have the claude argv.
      const resumed = payload.resume === true || (Array.isArray(argv) && argv.includes("--resume"));
      return resumed ? "Agent resumed" : "Agent started";
    }
    case "host/exit": {
      // The host's reasons are snake_case identifiers (idle_timeout, stop, ...).
      const reason =
        typeof payload.reason === "string" && payload.reason !== ""
          ? `, ${payload.reason.replaceAll("_", " ")}`
          : "";
      return `Agent exited (code ${String(payload.code ?? "?")})${reason}`;
    }
    case "host/worktree":
      return `Worktree recreated: ${String(payload.worktree ?? payload.path ?? "")}`;
    case "host/rewind":
      return payload.restore_files === true
        ? "Conversation and files rewound to before your last message"
        : "Conversation rewound to before your last message";
    case "host/rewind_failed":
      return "Rewind failed, the conversation is shown in full again";
    case "host/worktree_cleaned":
    case "host/warning":
      return typeof payload.message === "string" && payload.message !== ""
        ? payload.message
        : undefined;
    default:
      return undefined;
  }
}

// Turns the stored stream-json events into what the conversation shows. Pure,
// so the whole conversation is rebuilt on each change; sessions are small.
// The note the server writes in place of text it omitted after the retention
// period (store.OmittedNote). Change both together.
export const omittedNote = "[omitted after the retention period]";

const liveSessionStates = new Set(["starting", "running", "requires_action"]);
const refusedPromptMarker = "Original prompt:";

// What the session was started with. The model is not here: claude reports the
// one it really runs in its init event, which also covers a default (empty) model.
export type StartSettings = { effort: string; permissionMode: string };

// A rewind discards the turn that began at its from_seq. The events stay
// stored, but the conversation no longer has them. A rewind claude did not
// take (host/rewind_failed names it) hides nothing.
function withoutRewound(events: AgentEvent[]): AgentEvent[] {
  const failed = new Set(
    events.flatMap((event) => {
      const seq = rec(event.payload)?.rewind_seq;
      return event.type === "host/rewind_failed" && typeof seq === "number" ? [seq] : [];
    }),
  );
  // The failed marker itself stays out too: "Rewind failed" says it.
  const live = events.filter((event) => !(event.type === "host/rewind" && failed.has(event.seq)));
  const cuts = live.flatMap((event) => {
    const from = rec(event.payload)?.from_seq;
    return event.type === "host/rewind" && typeof from === "number"
      ? [{ from, until: event.seq }]
      : [];
  });
  if (cuts.length === 0) return live;
  return live.filter(
    (event) => !cuts.some((cut) => event.seq >= cut.from && event.seq < cut.until),
  );
}

export function buildTimeline(
  allEvents: AgentEvent[],
  sessionState: string,
  worktree: string,
  settings?: StartSettings,
): TimelineItem[] {
  const events = withoutRewound(allEvents);
  const answers = collectAnswers(events);
  // A request is still open while the session is live and no turn ended
  // after it. The state alone is not enough: claude reports requires_action
  // only when CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS is set.
  const live = liveSessionStates.has(sessionState);
  const lastResultSeq = events.reduce(
    (max, event) =>
      event.type === "result" || event.type.startsWith("result/") ? Math.max(max, event.seq) : max,
    0,
  );
  // Every host/start launches a new claude process, which knows nothing of
  // requests the previous one made. A request older than the last start can
  // never be answered, so it must not look open when the session is live again.
  const lastStartSeq = events.reduce(
    (max, event) => (event.type === "host/start" ? Math.max(max, event.seq) : max),
    0,
  );
  // Seq of the first result of each tool call. A result that follows an
  // unanswered request means claude resolved it itself.
  const resultSeq = new Map<string, number>();
  for (const event of events) {
    if (event.source !== "claude" || event.type !== "user") continue;
    for (const block of blocks(rec(event.payload) ?? {})) {
      if (block.type === "tool_result" && typeof block.tool_use_id === "string")
        if (!resultSeq.has(block.tool_use_id)) resultSeq.set(block.tool_use_id, event.seq);
    }
  }
  const items: TimelineItem[] = [];
  const tools = new Map<string, ToolItem>();

  const listFor = (parentId: unknown): TimelineItem[] => {
    const parent = typeof parentId === "string" ? tools.get(parentId) : undefined;
    return parent === undefined ? items : parent.children;
  };

  for (const event of events) {
    const payload = rec(event.payload) ?? {};
    if (event.source === "host" && event.type === "host/shell") {
      items.push({
        kind: "shell",
        key: `shell-${event.seq}`,
        seq: event.seq,
        at: event.created_at,
        command: typeof payload.command === "string" ? payload.command : "",
        output: typeof payload.output === "string" ? payload.output : "",
        exitCode: typeof payload.exit_code === "number" ? payload.exit_code : -1,
        durationMs: typeof payload.duration_ms === "number" ? payload.duration_ms : 0,
        timedOut: payload.timed_out === true,
      });
    } else if (event.source === "host") {
      const text = hostText(event);
      if (text !== undefined)
        items.push({
          kind: "system",
          key: `system-${event.seq}`,
          seq: event.seq,
          at: event.created_at,
          text,
        });
    } else if (event.source === "owner") {
      if (event.type !== "user") continue;
      const text = ownerText(payload);
      const images = blocks(payload).flatMap((b) => imageRef(b) ?? []);
      if (text !== "" || images.length > 0)
        items.push({
          kind: "owner",
          key: `owner-${event.seq}`,
          seq: event.seq,
          at: event.created_at,
          text,
          images,
        });
    } else if (event.type === "assistant") {
      const target = listFor(payload.parent_tool_use_id);
      // One event can hold several blocks, so the key needs the block index.
      for (const [index, block] of blocks(payload).entries()) {
        if (block.type === "text" && typeof block.text === "string" && block.text !== "") {
          target.push({
            kind: "text",
            key: `text-${event.seq}-${index}`,
            seq: event.seq,
            at: event.created_at,
            text: block.text,
          });
        } else if (imageRef(block) !== undefined) {
          const { id, mediaType } = imageRef(block)!;
          target.push({ kind: "image", key: `image-${event.seq}-${index}`, id, mediaType });
        } else if (block.type === "tool_use" && typeof block.id === "string") {
          const name = typeof block.name === "string" ? block.name : "";
          const tool: ToolItem = {
            kind: "tool",
            key: `tool-${block.id}`,
            seq: event.seq,
            at: event.created_at,
            id: block.id,
            name,
            summary: toolSummary(name, block.input, worktree),
            filePath: toolFilePath(name, block.input, worktree),
            input: block.input,
            resultImages: [],
            isError: false,
            children: [],
          };
          tools.set(block.id, tool);
          target.push(tool);
        }
      }
    } else if (event.type === "user") {
      // Claude replays the owner's own messages (string content); the owner
      // events already show them. Block content carries tool results.
      for (const block of blocks(payload)) {
        if (block.type !== "tool_result" || typeof block.tool_use_id !== "string") continue;
        const tool = tools.get(block.tool_use_id);
        if (tool === undefined) continue;
        tool.result = textOf(block.content);
        tool.resultImages = Array.isArray(block.content)
          ? block.content.flatMap((b) => {
              const found = imageRef(rec(b) ?? {});
              return found === undefined ? [] : [found];
            })
          : [];
        tool.isError = block.is_error === true;
      }
    } else if (event.type === "control_request/can_use_tool") {
      // The server stores the type with the request subtype appended.
      const request = rec(payload.request);
      const requestId = payload.request_id;
      if (request?.subtype !== "can_use_tool" || typeof requestId !== "string") continue;
      // Claude numbers its requests per process, so a resumed session can
      // re-use an ID. Only a response after this request answers it.
      const answer = answers.get(requestId)?.find((a) => a.seq > event.seq)?.answer;
      const toolUseId = request.tool_use_id;
      const result = typeof toolUseId === "string" ? resultSeq.get(toolUseId) : undefined;
      const selfResolved = answer === undefined && result !== undefined && result > event.seq;
      items.push({
        kind: "card",
        key: `card-${event.seq}`,
        seq: event.seq,
        at: event.created_at,
        requestId,
        toolName: typeof request.tool_name === "string" ? request.tool_name : "",
        input: request.input,
        answer,
        pending:
          answer === undefined &&
          !selfResolved &&
          live &&
          lastResultSeq < event.seq &&
          lastStartSeq < event.seq,
        selfResolved,
      });
    } else if (event.type === "system/init") {
      // Shown where the conversation (or a resumed process) starts, since the
      // settings cannot change afterwards. Without settings there is nothing to add.
      if (settings === undefined) continue;
      const model =
        typeof payload.model === "string" && payload.model !== "" ? payload.model : "default";
      // The backend's own conversation ID (claude's session, codex's thread),
      // so the owner can copy it to resume the conversation in another tool.
      const session =
        typeof payload.session_id === "string" && payload.session_id !== ""
          ? ` · session ${payload.session_id}`
          : "";
      items.push({
        kind: "system",
        key: `system-${event.seq}`,
        seq: event.seq,
        at: event.created_at,
        text: `Model ${model} · effort ${settings.effort || "default"} · mode ${settings.permissionMode}${session}`,
      });
    } else if (event.type === "system/informational") {
      // claude reports a refused prompt here, for example one a
      // UserPromptSubmit hook blocked. Without it the owner only sees an idle
      // agent. The refused prompt is cut off: it can be a whole subagent report.
      const content = typeof payload.content === "string" ? payload.content : "";
      const text = (content.split(refusedPromptMarker)[0] ?? "").trim();
      if (text !== "")
        items.push({
          kind: "system",
          key: `system-${event.seq}`,
          seq: event.seq,
          at: event.created_at,
          text,
        });
    } else if (event.type === "result" || event.type.startsWith("result/")) {
      const failed = payload.is_error === true;
      // A prompt claude refused still ends with a successful result that ran no
      // turn. Drawing a divider for it only adds "Turn done · 0s" lines.
      if (!failed && payload.num_turns === 0) continue;
      const errors = Array.isArray(payload.errors) ? payload.errors.map(String).join("\n") : "";
      items.push({
        kind: "turn",
        key: `turn-${event.seq}`,
        seq: event.seq,
        at: event.created_at,
        durationMs: typeof payload.duration_ms === "number" ? payload.duration_ms : 0,
        error: failed ? errors || String(payload.result ?? payload.subtype ?? "error") : undefined,
      });
    }
  }
  return items;
}
