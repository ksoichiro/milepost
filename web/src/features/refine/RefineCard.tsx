import { useQueryClient } from "@tanstack/react-query";
import { Children, type ReactNode } from "react";
import { useApplyRefinement, useDismissRefinement, useStartRefine } from "../../api/mutations";
import { queryKeys } from "../../api/queries";
import type { components } from "../../api/schema";
import { Markdown } from "../task-detail/Markdown";
import { BACKEND_LABELS, isBackend } from "./backends";
import styles from "./RefineCard.module.css";

type Schemas = components["schemas"];

type Props = {
  refinement: Schemas["Refinement"];
  comment: Schemas["Comment"];
  task: Schemas["TaskDetail"];
  // Opens the task's Ask tab about the objection; the button needs it.
  onAsk?(objection: { label: string; reason: string }): void;
  // Saves an edit that autosave has not sent yet. False means it could not be
  // saved, and Apply must not go on over text that is only in the editor.
  beforeApply?(): Promise<boolean>;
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

// Which CLI produced the run, kept in the history so a failure or a odd
// proposal can be traced to Claude Code or Codex.
function RanWith({ backend }: { backend: string }) {
  if (!isBackend(backend)) return null;
  return <small className={styles.backend}>Ran with {BACKEND_LABELS[backend]}</small>;
}

export function RefineCard({ refinement, comment, task, onAsk, beforeApply }: Props) {
  const qc = useQueryClient();
  const apply = useApplyRefinement(task.display_id, task.prefix);
  const dismiss = useDismissRefinement(task.display_id, task.prefix);
  const start = useStartRefine(task.display_id);
  const running = task.refinements?.some((run) => run.state === "running") ?? false;

  if (refinement.state === "failed") {
    // The owner stopped the run: the heading says it all, and the comment
    // ("Refine was stopped.") would only repeat it.
    const stopped = refinement.error_kind === "cancelled";
    // The comment starts with the "Refine failed:" label the heading replaces.
    const reason = comment.body.replace(/^Refine failed:\s*/, "");
    return (
      <div className={`${styles.card} ${styles.failed}`}>
        <h4 className={styles.heading}>{stopped ? "Refine stopped" : "Refine failed"}</h4>
        <RanWith backend={refinement.backend} />
        {!stopped && <Markdown>{reason}</Markdown>}
        {refinement.sign_in_retry_at && (
          <small className={styles.backend}>
            Auto refine will try again after{" "}
            {new Date(refinement.sign_in_retry_at).toLocaleTimeString([], {
              hour: "2-digit",
              minute: "2-digit",
            })}{" "}
            if the sign-in is restored.
          </small>
        )}
        <div className={styles.actions}>
          <button
            type="button"
            className={styles.button}
            disabled={running || start.isPending}
            // The same CLI as the run that failed, so a retry does not silently
            // switch between Claude Code and Codex.
            onClick={() =>
              start.mutate(isBackend(refinement.backend) ? refinement.backend : undefined)
            }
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
  const isEdited = (current: Schemas["TaskDetail"]) =>
    current.title !== refinement.base_title ||
    (current.body ?? "") !== (refinement.base_body ?? "");

  const onApply = async () => {
    let current = task;
    if (beforeApply) {
      if (!(await beforeApply())) return;
      // The save changed the task after this render's copy was taken.
      current = qc.getQueryData<Schemas["TaskDetail"]>(queryKeys.task(task.display_id)) ?? task;
    }
    if (isEdited(current) && !window.confirm(editedWarning)) return;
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
        Objection ({refinement.objection_label ?? refinement.objection_kind})
      </h5>
      <Markdown>{refinement.objection_reason}</Markdown>
      {onAsk && (
        <button
          type="button"
          className={styles.button}
          aria-label="Ask about this objection"
          onClick={() =>
            onAsk({
              label: refinement.objection_label ?? refinement.objection_kind ?? "",
              reason: refinement.objection_reason ?? "",
            })
          }
        >
          Ask about this
        </button>
      )}
    </div>
  );

  const content = (
    <>
      {objection}
      <div className={styles.title}>
        <strong>Title:</strong> {refinement.proposed_title}
      </div>
      {refinement.proposed_label && (
        <div className={styles.title}>
          <strong>Label:</strong> {refinement.proposed_label}
        </div>
      )}
      <Markdown components={{ strong: Strong }}>{refinement.proposed_body ?? ""}</Markdown>
      <div className={styles.actions}>
        <button
          type="button"
          className={styles.button}
          disabled={applied || dismissed || deciding}
          onClick={() => void onApply()}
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
        {/* The heading lives inside the summary so the objection's h5 below
            still sits under an h4 when the card is folded. */}
        <summary className={styles.summary}>
          <h4 className={`${styles.heading} ${styles.summaryHeading}`}>
            Refine proposal ({folded})
          </h4>
        </summary>
        {content}
      </details>
    );
  }

  return (
    <div className={styles.card}>
      <h4 className={styles.heading}>Refine proposal</h4>
      <RanWith backend={refinement.backend} />
      {content}
    </div>
  );
}
