import type { components } from "../../api/schema";
import { relativeTime } from "../../lib/relativeTime";
import { Markdown } from "./Markdown";
import styles from "./Activity.module.css";

type Schemas = components["schemas"];

type Props = {
  comments: Schemas["Comment"][];
  activity: Schemas["Activity"][];
};

type Entry =
  | { kind: "comment"; at: string; entry: Schemas["Comment"] }
  | { kind: "change"; at: string; entry: Schemas["Activity"] };

function Time({ iso }: { iso: string }) {
  return (
    <time className={styles.time} dateTime={iso} title={iso}>
      {relativeTime(iso)}
    </time>
  );
}

export function Activity({ comments, activity }: Props) {
  // ISO timestamps of one format sort as strings; Date parsing is not needed.
  const entries: Entry[] = [
    ...comments.map((entry) => ({ kind: "comment" as const, at: entry.created_at, entry })),
    ...activity.map((entry) => ({ kind: "change" as const, at: entry.at, entry })),
  ].sort((a, b) => new Date(a.at).getTime() - new Date(b.at).getTime());

  if (entries.length === 0) return <p className={styles.empty}>No activity yet.</p>;

  return (
    <ol className={styles.list} aria-label="Activity">
      {entries.map((item) =>
        item.kind === "comment" ? (
          <li key={item.entry.id} className={styles.comment}>
            <div className={styles.meta}>
              <strong>{item.entry.actor}</strong> <Time iso={item.at} />
            </div>
            <Markdown>{item.entry.body}</Markdown>
          </li>
        ) : (
          <li key={item.entry.id} className={styles.change}>
            {item.entry.actor} changed {item.entry.field} from {item.entry.old_value ?? "none"} to{" "}
            {item.entry.new_value ?? "none"} <Time iso={item.at} />
          </li>
        ),
      )}
    </ol>
  );
}
