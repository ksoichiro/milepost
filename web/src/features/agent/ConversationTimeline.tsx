import { memo, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { AgentMarkdown } from "./AgentMarkdown";
import { useOpenFile } from "./openFile";
import { omittedNote, type TimelineItem } from "./timeline";
import styles from "./ConversationTimeline.module.css";
import { AgentImage } from "./AgentImage";
import { PermissionCard } from "./PermissionCard";
import { OwnerEdit } from "./OwnerEdit";
import { QuestionCard } from "./QuestionCard";
import { formatStamp } from "./stamp";
import { Skeleton } from "../../components/Skeleton";

// Within this distance of the bottom the view keeps following new items.
const followThresholdPx = 40;

// Older events are requested before the owner reaches the top, so the page is
// usually there in time.
const olderThresholdPx = 300;

function formatDuration(ms: number): string {
  const total = Math.round(ms / 1000);
  if (total < 60) return `${total}s`;
  return `${Math.floor(total / 60)}m ${total % 60}s`;
}

// When the event was recorded. Always shown: it is for working out afterwards
// what happened when, so it must not need a hover.
function Stamp({ at }: { at?: string }) {
  const text = at === undefined ? "" : formatStamp(at);
  if (text === "") return null;
  return (
    <time className={styles.stamp} dateTime={at}>
      {text}
    </time>
  );
}

function pretty(value: unknown): string {
  return typeof value === "string" ? value : (JSON.stringify(value, null, 2) ?? "");
}

// Only a live session can still be running a tool; after a failure or stop a
// tool without a result never got one.
const liveStates = new Set(["starting", "running", "requires_action"]);

// Compares what can change between two builds of the same item, so a long
// conversation does not re-render (and re-parse Markdown) on every new event.
function sameItem(a: TimelineItem, b: TimelineItem): boolean {
  if (a.kind !== b.kind || a["key"] !== b["key"]) return false;
  switch (a.kind) {
    case "owner": {
      const o = b as typeof a;
      return (
        a.text === o.text &&
        a.images.length === o.images.length &&
        a.images.every((image, i) => image.id === o.images[i]!.id)
      );
    }
    case "text":
    case "system":
      return a.text === (b as typeof a).text;
    case "image":
      return a.id === (b as typeof a).id;
    case "shell": {
      const o = b as typeof a;
      return a.output === o.output && a.exitCode === o.exitCode && a.timedOut === o.timedOut;
    }
    case "turn": {
      const o = b as typeof a;
      return a.durationMs === o.durationMs && a.error === o.error;
    }
    case "card": {
      const o = b as typeof a;
      return (
        a.pending === o.pending &&
        a.answer?.behavior === o.answer?.behavior &&
        a.answer?.text === o.answer?.text
      );
    }
    case "tool": {
      const o = b as typeof a;
      return (
        a.summary === o.summary &&
        a.result === o.result &&
        a.resultImages.length === o.resultImages.length &&
        a.resultImages.every((image, i) => image.id === o.resultImages[i]!.id) &&
        a.isError === o.isError &&
        a.children.length === o.children.length &&
        a.children.every((child, i) => sameItem(child, o.children[i]!))
      );
    }
  }
}

function ToolRow({
  item,
  live,
  sessionId,
}: {
  item: Extract<TimelineItem, { kind: "tool" }>;
  live: boolean;
  sessionId: string;
}) {
  const [open, setOpen] = useState(false);
  const opener = useOpenFile();
  const filePath = item.filePath;
  return (
    <div className={styles.tool} data-error={item.isError || undefined}>
      <button
        type="button"
        className={styles.toolHead}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <span className={styles.toolName}>{item.name}</span>
        <span className={styles.toolSummary}>{item.summary}</span>
        {item.result === undefined && (
          <span className={styles.toolRunning}>{live ? "running" : "no result"}</span>
        )}
        <Stamp at={item.at} />
      </button>
      {open && (
        <div className={styles.toolBody}>
          {opener !== undefined && filePath !== undefined && (
            <button type="button" className={styles.openFile} onClick={() => opener.open(filePath)}>
              Open {filePath}
            </button>
          )}
          <pre className={styles.pre}>{pretty(item.input)}</pre>
          {item.result !== undefined && (
            <pre className={styles.pre} data-error={item.isError || undefined}>
              {item.result}
            </pre>
          )}
          {item.resultImages.map((image, index) => (
            <AgentImage
              key={`${index}-${image.id}`}
              sessionId={sessionId}
              id={image.id}
              size="reply"
            />
          ))}
          {item.children.length > 0 && (
            <div className={styles.children}>
              {item.children.map((child) => (
                <Item key={child["key"]} item={child} live={live} sessionId={sessionId} />
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function ShellRow({ item }: { item: Extract<TimelineItem, { kind: "shell" }> }) {
  const [open, setOpen] = useState(false);
  const failed = item.timedOut || item.exitCode !== 0;
  const status = item.timedOut ? "timed out" : `exit ${item.exitCode}`;
  return (
    <div className={styles.tool} data-error={failed || undefined}>
      <button
        type="button"
        className={styles.toolHead}
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      >
        <span className={styles.toolName}>!</span>
        <span className={styles.toolSummary}>{item.command}</span>
        <span className={styles.toolRunning}>
          {status} · {(item.durationMs / 1000).toFixed(1)}s
        </span>
        <Stamp at={item.at} />
      </button>
      {open && (
        <div className={styles.toolBody}>
          <pre className={styles.pre}>{item.output === "" ? "(no output)" : item.output}</pre>
        </div>
      )}
    </div>
  );
}

// The headers of an AskUserQuestion input (the question text when a header is
// missing), joined. Unreadable input gives "".
function questionHeading(input: unknown): string {
  const questions =
    typeof input === "object" && input !== null
      ? (input as { questions?: unknown }).questions
      : undefined;
  if (!Array.isArray(questions)) return "";
  return questions
    .map((q: unknown) => {
      if (typeof q !== "object" || q === null) return "";
      const { header, question } = q as { header?: unknown; question?: unknown };
      if (typeof header === "string" && header !== "") return header;
      return typeof question === "string" ? question : "";
    })
    .filter((text) => text !== "")
    .join(" · ");
}

function CardRow({
  item,
  sessionId,
}: {
  item: Extract<TimelineItem, { kind: "card" }>;
  sessionId: string;
}) {
  if (item.pending) {
    return (
      <>
        <Stamp at={item.at} />
        {item.toolName === "AskUserQuestion" ? (
          <QuestionCard sessionId={sessionId} item={item} />
        ) : (
          <PermissionCard sessionId={sessionId} item={item} />
        )}
      </>
    );
  }
  // An answered question is something the owner said, so it reads like an
  // owner message: a bubble with the answer, under the question's header.
  if (
    item.toolName === "AskUserQuestion" &&
    item.answer?.behavior === "allow" &&
    item.answer.text !== ""
  ) {
    const heading = questionHeading(item.input);
    return (
      <div className={`${styles.owner} ${styles.answer}`} data-answer>
        {heading !== "" && (
          <span className={styles.answerHeader} data-answer-header>
            {heading}
          </span>
        )}
        <span>{item.answer.text}</span>
        <Stamp at={item.at} />
      </div>
    );
  }
  // Otherwise one line. A question's answer is sent as an "allow"
  // response, but it is an answer, not a permission grant, so it is not
  // labeled "allowed".
  const verb =
    item.answer?.behavior === "deny"
      ? "denied"
      : item.toolName === "AskUserQuestion"
        ? "answered"
        : "allowed";
  const label =
    item.answer === undefined
      ? item.selfResolved
        ? "auto-allowed"
        : "void"
      : `${verb}${item.answer.text !== "" ? `: ${item.answer.text}` : ""}`;
  return (
    <div
      className={styles.card}
      data-state={item.answer === undefined && !item.selfResolved ? "void" : "answered"}
    >
      <span className={styles.toolName}>{item.toolName}</span>
      <span>{label}</span>
      <Stamp at={item.at} />
    </div>
  );
}

const Item = memo(
  function Item({
    item,
    live,
    sessionId,
    editable = false,
    editing = false,
    chat = false,
    onEditingChange,
  }: {
    item: TimelineItem;
    live: boolean;
    sessionId: string;
    // The owner message that can be edited and redone (rewindTarget).
    editable?: boolean;
    // Its edit form is open, which keeps it even when the message stopped being
    // editable, so the draft is not lost.
    editing?: boolean;
    chat?: boolean;
    onEditingChange?: (key: string, editing: boolean) => void;
  }) {
    switch (item.kind) {
      case "owner":
        return (
          <div className={styles.owner}>
            {item.images.map((image, index) => (
              <AgentImage
                // The same image may be attached twice in one message.
                key={`${index}-${image.id}`}
                sessionId={sessionId}
                id={image.id}
                size="message"
              />
            ))}
            {item.text}
            <Stamp at={item.at} />
            {(editable || editing) && (
              <OwnerEdit
                sessionId={sessionId}
                text={item.text}
                chat={chat}
                stale={!editable}
                onEditingChange={(open) => onEditingChange?.(item["key"], open)}
              />
            )}
          </div>
        );
      case "image":
        return <AgentImage sessionId={sessionId} id={item.id} size="reply" />;
      case "text":
        return (
          <div className={styles.text}>
            {item.text === omittedNote ? (
              <p className={styles.omitted}>Omitted after the retention period</p>
            ) : (
              <AgentMarkdown>{item.text}</AgentMarkdown>
            )}
            <Stamp at={item.at} />
          </div>
        );
      case "tool":
        return <ToolRow item={item} live={live} sessionId={sessionId} />;
      case "card":
        return <CardRow item={item} sessionId={sessionId} />;
      case "turn":
        return (
          <div className={styles.turn} data-error={item.error !== undefined || undefined}>
            <span>
              {item.error !== undefined ? "Turn failed" : "Turn done"}
              {item.durationMs > 0 && ` · ${formatDuration(item.durationMs)}`}
              {item.at !== undefined && " · "}
              <Stamp at={item.at} />
            </span>
            {item.error !== undefined && <span className={styles.turnError}>{item.error}</span>}
          </div>
        );
      case "shell":
        return <ShellRow item={item} />;
      case "system":
        return (
          <div className={styles.system}>
            {item.text} <Stamp at={item.at} />
          </div>
        );
    }
  },
  (prev, next) =>
    prev.live === next.live &&
    prev.sessionId === next.sessionId &&
    prev.editable === next.editable &&
    prev.editing === next.editing &&
    prev.chat === next.chat &&
    sameItem(prev.item, next.item),
);

export function Timeline({
  items,
  sessionState,
  sessionId,
  editableKey,
  chat = false,
  loaded,
  failed = false,
  hasOlder,
  loadingOlder,
  onNeedOlder,
  jumpSignal = 0,
}: {
  items: TimelineItem[];
  sessionState: string;
  sessionId: string;
  editableKey?: string;
  chat?: boolean;
  loaded: boolean;
  // The first page will not come, so waiting for it would never end.
  failed?: boolean;
  hasOlder: boolean;
  loadingOlder: boolean;
  onNeedOlder(): void;
  // Changes when the owner sent something from this browser: the view goes to
  // the bottom and follows again.
  jumpSignal?: number;
}) {
  const live = liveStates.has(sessionState);
  const ref = useRef<HTMLDivElement>(null);
  const following = useRef(true);
  const contentRef = useRef<HTMLDivElement>(null);
  // Distance from the bottom, so a prepended page can restore the view.
  const fromBottom = useRef(0);
  const firstKey = useRef<string | undefined>(undefined);
  const wasLoadingOlder = useRef(false);
  // The message whose edit form is open. It keeps the form when another client
  // sends and the message stops being editable.
  const [editingKey, setEditingKey] = useState<string>();
  const onEditingChange = useCallback((key: string, open: boolean) => {
    setEditingKey((cur) => (open ? key : cur === key ? undefined : cur));
  }, []);

  function needOlder(el: HTMLDivElement) {
    // A view that is not filled has scrollTop 0, so it is covered too.
    if (loaded && hasOlder && !loadingOlder && el.scrollTop <= olderThresholdPx) onNeedOlder();
  }

  function onScroll() {
    const el = ref.current;
    if (el === null) return;
    fromBottom.current = el.scrollHeight - el.scrollTop;
    following.current = fromBottom.current - el.clientHeight <= followThresholdPx;
    needOlder(el);
  }

  useLayoutEffect(() => {
    const el = ref.current;
    if (el === null) return;
    const key = items[0]?.["key"];
    if (following.current) {
      el.scrollTop = el.scrollHeight;
    } else if (key !== firstKey.current || loadingOlder !== wasLoadingOlder.current) {
      // Older items or the "Loading earlier" line changed above the view: keep what the
      // owner is reading in place. Browsers do not scroll-anchor at offset 0, so the line
      // would otherwise push the content down.
      const target = el.scrollHeight - fromBottom.current;
      // Scroll anchoring may already have put the view there (within a subpixel). A
      // programmatic write could cut a touch fling short.
      if (Math.abs(target - el.scrollTop) >= 1) el.scrollTop = target;
    }
    firstKey.current = key;
    wasLoadingOlder.current = loadingOlder;
    fromBottom.current = el.scrollHeight - el.scrollTop;
    needOlder(el);
    // needOlder only reads the props listed here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [items, loaded, hasOlder, loadingOlder, onNeedOlder]);

  const seenJump = useRef(jumpSignal);
  useLayoutEffect(() => {
    if (seenJump.current === jumpSignal) return;
    seenJump.current = jumpSignal;
    const el = ref.current;
    if (el === null) return;
    following.current = true;
    el.scrollTop = el.scrollHeight;
    fromBottom.current = el.scrollHeight - el.scrollTop;
  }, [jumpSignal]);

  // A thumbnail grows from its placeholder once it loads, which moves the
  // bottom away under a view that is following it. No ResizeObserver (jsdom):
  // the layout effect above is all there is.
  useEffect(() => {
    const el = ref.current;
    const content = contentRef.current;
    if (el === null || content === null || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => {
      if (following.current) el.scrollTop = el.scrollHeight;
    });
    observer.observe(content);
    return () => observer.disconnect();
  }, []);

  return (
    <div ref={ref} className={styles.timeline} onScroll={onScroll} data-testid="timeline">
      <div ref={contentRef} className={styles.content}>
        {!loaded && failed && (
          <p className={styles.firstLoad} role="alert">
            Could not load the conversation.
          </p>
        )}
        {!loaded && !failed && (
          <>
            <p className={styles.firstLoad}>Loading conversation…</p>
            <Skeleton rows={4} />
          </>
        )}
        {loaded && loadingOlder && <div className={styles.loading}>Loading earlier…</div>}
        {loaded &&
          items.map((item) => (
            <Item
              key={item["key"]}
              item={item}
              live={live}
              sessionId={sessionId}
              editable={item["key"] === editableKey}
              editing={item["key"] === editingKey}
              chat={chat}
              onEditingChange={onEditingChange}
            />
          ))}
      </div>
    </div>
  );
}
