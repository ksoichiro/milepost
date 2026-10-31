import { useLayoutEffect, useRef, useState } from "react";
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

function ToolRow({ item }: { item: Extract<TimelineItem, { kind: "tool" }> }) {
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
        {item.result === undefined && <span className={styles.toolRunning}>running</span>}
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
                <Item key={`${child.kind}-${child.seq}`} item={child} />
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

function Item({ item }: { item: TimelineItem }) {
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
      return <ToolRow item={item} />;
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
}

export function Timeline({ items }: { items: TimelineItem[] }) {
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
        <Item key={`${item.kind}-${item.seq}`} item={item} />
      ))}
    </div>
  );
}
