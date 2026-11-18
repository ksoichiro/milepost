import { useState, type ReactNode } from "react";
import type { components } from "../../api/schema";
import { relativeTime } from "../../lib/relativeTime";
import { RefineCard } from "../refine/RefineCard";
import { usePreferences } from "../../lib/preferences";
import { CommentBody } from "./CommentActions";
import { lineDiff } from "./lineDiff";
import styles from "./Activity.module.css";

type Schemas = components["schemas"];

type Props = {
  comments: Schemas["Comment"][];
  activity: Schemas["Activity"][];
  refinements: Schemas["Refinement"][];
  task: Schemas["TaskDetail"];
  onAsk?(objection: { label: string; reason: string }): void;
  beforeApply?(): Promise<boolean>;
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

function describe(change: Schemas["Activity"]): ReactNode {
  if (change.field === "refine" && change.new_value === "started") {
    return `${change.actor} started refine`;
  }
  if (change.field === "refine" && change.new_value === "applied") {
    return `${change.actor} applied a refine proposal`;
  }
  if (change.field === "refine" && change.new_value === "reviewed") {
    return `${change.actor} reviewed a refine proposal`;
  }
  if (change.field === "refine" && change.new_value === "dismissed") {
    return `${change.actor} dismissed a refine proposal`;
  }
  if (change.field === "body") {
    return `${change.actor} changed description`;
  }
  if (change.field === "images") {
    return `${change.actor} changed the images`;
  }
  if (change.field === "agent_auto_start") {
    return `${change.actor} auto-started an agent session`;
  }
  if (change.field === "pull_request") {
    const url = change.new_value ?? change.old_value ?? "";
    const n = /\/pull\/(\d+)/.exec(url)?.[1] ?? url;
    // The stored URL is normalized to scheme://host/<owner>/<repo>/pull/<n>
    // on the server, but only http(s) is trusted as a link target.
    const pr = /^https?:\/\//.test(url) ? (
      <a href={url} target="_blank" rel="noopener noreferrer">
        PR #{n}
      </a>
    ) : (
      `PR #${n}`
    );
    return (
      <>
        {change.actor} {change.new_value ? "linked" : "unlinked"} {pr}
      </>
    );
  }
  // An empty summary is stored as "" rather than null; both mean none.
  return `${change.actor} changed ${change.field} from ${change.old_value || "none"} to ${change.new_value || "none"}`;
}

const SIGN = { add: "+", del: "-", same: " " } as const;

// Rows written before the store kept body values have neither side, so there
// is nothing to show and no toggle.
function BodyDiff({ change }: { change: Schemas["Activity"] }) {
  const [open, setOpen] = useState(false);
  if (change.old_value === null && change.new_value === null) return null;
  return (
    <>
      <button
        type="button"
        className={styles.toggle}
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
      >
        {open ? "Hide changes" : "Show changes"}
      </button>
      {open && (
        <pre className={styles.diff} aria-label="Description changes">
          {lineDiff(change.old_value, change.new_value).map((line, i) => (
            <span
              key={i}
              className={`${styles.diffLine} ${line.kind === "same" ? "" : styles[line.kind]}`}
            >
              <span aria-hidden="true">{SIGN[line.kind]} </span>
              <span>{line.text}</span>
            </span>
          ))}
        </pre>
      )}
    </>
  );
}

export function Activity({ comments, activity, refinements, task, onAsk, beforeApply }: Props) {
  // ISO timestamps of one format sort as strings; Date parsing is not needed.
  const entries: Entry[] = [
    ...comments.map((entry) => ({ kind: "comment" as const, at: entry.created_at, entry })),
    ...activity.map((entry) => ({ kind: "change" as const, at: entry.at, entry })),
  ].sort((a, b) => new Date(a.at).getTime() - new Date(b.at).getTime());

  // A refine run's result is a comment; the run it belongs to decides how it
  // is drawn.
  const { actor } = usePreferences();
  // The server refuses to change any comment a refine run points at, even a
  // run that is not drawn as a card (applied or dismissed).
  const holdsRefineResult = (commentId: string) =>
    refinements.some((candidate) => candidate.comment_id === commentId);
  const renderBody = (comment: Schemas["Comment"]) => {
    const run = refinements.find(
      (candidate) =>
        candidate.comment_id === comment.id &&
        (candidate.state === "succeeded" || candidate.state === "failed"),
    );
    return run ? (
      <RefineCard
        refinement={run}
        comment={comment}
        task={task}
        onAsk={onAsk}
        beforeApply={beforeApply}
      />
    ) : (
      <CommentBody
        taskId={task.display_id}
        comment={comment}
        editable={comment.actor === actor && !holdsRefineResult(comment.id)}
      />
    );
  };

  if (entries.length === 0) return <p className={styles.empty}>No activity yet.</p>;

  return (
    <ol className={styles.list} aria-label="Activity">
      {entries.map((item) =>
        item.kind === "comment" ? (
          <li key={item.entry.id} className={styles.comment}>
            <div className={styles.meta}>
              <strong>{item.entry.actor}</strong> <Time iso={item.at} />
              {item.entry.updated_at !== item.entry.created_at && (
                <span className={styles.edited} title={item.entry.updated_at}>
                  (edited)
                </span>
              )}
            </div>
            {renderBody(item.entry)}
          </li>
        ) : (
          <li key={item.entry.id} className={styles.change}>
            {describe(item.entry)} <Time iso={item.at} />
            {item.entry.field === "body" && <BodyDiff change={item.entry} />}
          </li>
        ),
      )}
    </ol>
  );
}
