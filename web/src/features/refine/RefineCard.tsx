import { Children, type ReactNode } from "react";
import { useApplyRefinement, useDismissRefinement, useStartRefine } from "../../api/mutations";
import type { components } from "../../api/schema";
import { Markdown } from "../task-detail/Markdown";
import styles from "./RefineCard.module.css";

type Schemas = components["schemas"];

type Props = {
  refinement: Schemas["Refinement"];
  comment: Schemas["Comment"];
  task: Schemas["TaskDetail"];
};

// Same labels as the proposal comment the server writes.
const objectionLabels: Record<string, string> = {
  resolved: "already resolved",
  gone: "target gone",
  conflict: "conflicts with the repository",
};

const editedWarning =
  "This task was edited after refine started. The proposal does not include those edits. Apply anyway?";

function textOf(children: ReactNode): string {
  return Children.toArray(children)
    .map((child) => (typeof child === "string" || typeof child === "number" ? String(child) : ""))
    .join("");
}

// Strong text in square brackets is a blank the proposal could not fill in.
function Strong({ children }: { children?: ReactNode }) {
  const text = textOf(children);
  const blank = text.startsWith("[") && text.endsWith("]");
  return <strong className={blank ? styles.blank : undefined}>{children}</strong>;
}

export function RefineCard({ refinement, comment, task }: Props) {
  const apply = useApplyRefinement(task.display_id, task.prefix);
  const dismiss = useDismissRefinement(task.display_id, task.prefix);
  const start = useStartRefine(task.display_id);
  const running = task.refinements?.some((run) => run.state === "running") ?? false;

  if (refinement.state === "failed") {
    // The comment starts with the "Refine failed:" label the heading replaces.
    const reason = comment.body.replace(/^Refine failed:\s*/, "");
    return (
      <div className={`${styles.card} ${styles.failed}`}>
        <h4 className={styles.heading}>Refine failed</h4>
        <Markdown>{reason}</Markdown>
        <div className={styles.actions}>
          <button
            type="button"
            className={styles.button}
            disabled={running || start.isPending}
            onClick={() => start.mutate()}
          >
            Retry
          </button>
        </div>
      </div>
    );
  }

  const applied = refinement.applied_at !== null;
  const dismissed = refinement.dismissed_at !== null;
  const deciding = apply.isPending || dismiss.isPending;
  const edited =
    task.title !== refinement.base_title || (task.body ?? "") !== (refinement.base_body ?? "");

  const onApply = () => {
    if (edited && !window.confirm(editedWarning)) return;
    apply.mutate(refinement.id);
  };

  // Only the latest open proposal is still a decision to make; applied,
  // dismissed or superseded ones stay in the timeline as history, folded to
  // their label.
  const superseded = (task.refinements ?? []).some(
    (run) =>
      run.id !== refinement.id &&
      run.state === "succeeded" &&
      run.started_at > refinement.started_at,
  );
  const folded = applied
    ? refinement.auto_applied
      ? "auto-applied"
      : "applied"
    : dismissed
      ? "dismissed"
      : superseded
        ? "superseded"
        : null;

  const objection = refinement.objection_kind && refinement.objection_reason && (
    <div className={styles.objection}>
      <h5 className={styles.objectionHeading}>
        Objection ({objectionLabels[refinement.objection_kind] ?? refinement.objection_kind})
      </h5>
      <Markdown>{refinement.objection_reason}</Markdown>
    </div>
  );

  const content = (
    <>
      {objection}
      <div className={styles.title}>
        <strong>Title:</strong> {refinement.proposed_title}
      </div>
      <Markdown components={{ strong: Strong }}>{refinement.proposed_body ?? ""}</Markdown>
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.button}
          disabled={applied || dismissed || deciding}
          onClick={onApply}
        >
          {applied ? "Applied" : dismissed ? "Dismissed" : "Apply"}
        </button>
        {!folded && (
          <button
            type="button"
            className={styles.button}
            disabled={deciding}
            onClick={() => dismiss.mutate(refinement.id)}
          >
            Dismiss
          </button>
        )}
      </div>
    </>
  );

  if (folded) {
    return (
      <details className={styles.card}>
        <summary className={`${styles.heading} ${styles.summary}`}>
          Refine proposal ({folded})
        </summary>
        {content}
      </details>
    );
  }

  return (
    <div className={styles.card}>
      <h4 className={styles.heading}>Refine proposal</h4>
      {content}
    </div>
  );
}
