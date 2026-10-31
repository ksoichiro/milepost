import { memo, useLayoutEffect, useRef, useState } from "react";
import { Markdown } from "../task-detail/Markdown";
import type { TimelineItem } from "./timeline";
import styles from "./ConversationTimeline.module.css";

// Within this distance of the bottom the view keeps following new items.
const followThresholdPx = 40;

function formatDuration(ms: number): string {
  const total = Math.round(ms / 1000);
  if (total < 60) return `${total}s`;
  return `${Math.floor(total / 60)}m ${total % 60}s`;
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
    case "owner":
    case "text":
    case "system":
      return a.text === (b as typeof a).text;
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
        a.result === o.result &&
        a.isError === o.isError &&
        a.children.length === o.children.length &&
        a.children.every((child, i) => sameItem(child, o.children[i]!))
      );
    }
  }
}

function ToolRow({ item, live }: { item: Extract<TimelineItem, { kind: "tool" }>; live: boolean }) {
  const [open, setOpen] = useState(false);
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
      </button>
      {open && (
        <div className={styles.toolBody}>
          <pre className={styles.pre}>{pretty(item.input)}</pre>
          {item.result !== undefined && (
            <pre className={styles.pre} data-error={item.isError || undefined}>
              {item.result}
            </pre>
          )}
          {item.children.length > 0 && (
            <div className={styles.children}>
              {item.children.map((child) => (
                <Item key={child["key"]} item={child} live={live} />
              ))}
            </div>
          )}
        </div>
      )}
    </div>
  );
}

// Task 12 replaces this with the interactive cards.
function CardPlaceholder({ item }: { item: Extract<TimelineItem, { kind: "card" }> }) {
  const label = item.answer !== undefined ? "answered" : item.pending ? "pending" : "void";
  return (
    <div className={styles.card} data-state={label}>
      <span className={styles.toolName}>{item.toolName}</span>
      <span className={styles.cardState}>{label}</span>
    </div>
  );
}

const Item = memo(
  function Item({ item, live }: { item: TimelineItem; live: boolean }) {
    switch (item.kind) {
      case "owner":
        return <div className={styles.owner}>{item.text}</div>;
      case "text":
        return (
          <div className={styles.text}>
            <Markdown>{item.text}</Markdown>
          </div>
        );
      case "tool":
        return <ToolRow item={item} live={live} />;
      case "card":
        return <CardPlaceholder item={item} />;
      case "turn":
        return (
          <div className={styles.turn} data-error={item.error !== undefined || undefined}>
            <span>
              {item.error !== undefined ? "Turn failed" : "Turn done"}
              {item.durationMs > 0 && ` · ${formatDuration(item.durationMs)}`}
            </span>
            {item.error !== undefined && <span className={styles.turnError}>{item.error}</span>}
          </div>
        );
      case "system":
        return <div className={styles.system}>{item.text}</div>;
    }
  },
  (prev, next) => prev.live === next.live && sameItem(prev.item, next.item),
);

export function Timeline({ items, sessionState }: { items: TimelineItem[]; sessionState: string }) {
  const live = liveStates.has(sessionState);
  const ref = useRef<HTMLDivElement>(null);
  const following = useRef(true);

  function onScroll() {
    const el = ref.current;
    if (el === null) return;
    following.current = el.scrollHeight - el.scrollTop - el.clientHeight <= followThresholdPx;
  }

  useLayoutEffect(() => {
    const el = ref.current;
    if (el !== null && following.current) el.scrollTop = el.scrollHeight;
  }, [items]);

  return (
    <div ref={ref} className={styles.timeline} onScroll={onScroll} data-testid="timeline">
      {items.map((item) => (
        <Item key={item["key"]} item={item} live={live} />
      ))}
    </div>
  );
}
