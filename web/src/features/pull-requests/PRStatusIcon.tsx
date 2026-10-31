import { GitMerge, GitPullRequest, GitPullRequestClosed, GitPullRequestDraft } from "lucide-react";
import { type PRStatusLike, prStateKey } from "./prStatus";
import styles from "./PRStatus.module.css";

const icons = {
  open: GitPullRequest,
  draft: GitPullRequestDraft,
  merged: GitMerge,
  closed: GitPullRequestClosed,
};

// A pull request never checked has no state, so it shows the plain open icon
// in the muted color rather than a state it may not have.
export function PRStatusIcon({ pr, size = 13 }: { pr: PRStatusLike; size?: number }) {
  const key = prStateKey(pr);
  const Icon = key === null ? GitPullRequest : icons[key];
  return (
    <Icon className={styles.icon} data-state={key ?? "unknown"} size={size} aria-hidden="true" />
  );
}
