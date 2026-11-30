import { Link } from "@tanstack/react-router";
import type { components } from "../../api/schema";
import styles from "./MergeReviewLink.module.css";

type BranchMerge = components["schemas"]["BranchMerge"];

// Shows the owner's mark on a merged branch and links to its row in the Merged
// view, where the mark is changed. The marks are edited in that one place only.
export function MergeReviewLink({ prefix, merge }: { prefix: string; merge: BranchMerge }) {
  if (!merge.known || merge.stage === "branch" || merge.merge_commit === "") return null;
  const review = merge.review;
  // A merge the owner made with Merge or Merge and finish needs no review.
  const label = review
    ? review.verdict === "ok"
      ? "OK"
      : "Problem"
    : merge.owner_merged
      ? "Owner merged"
      : "Not reviewed";
  return (
    <Link
      to="/p/$prefix/branches"
      params={{ prefix }}
      search={{ view: "merged", sha: merge.merge_commit }}
      className={styles.link}
      data-verdict={review?.verdict}
      title={
        review?.note
          ? `${label}: ${review.note}. Open it in the Merged view`
          : "Open it in the Merged view"
      }
      aria-label={`Merge review: ${label}`}
    >
      {label}
    </Link>
  );
}
