import { GitMerge, GitPullRequest, GitPullRequestClosed, GitPullRequestDraft } from "lucide-react";
import { type PRStatusLike, prStateKey } from "./prStatus";
import styles from "./PRStatus.module.css";

const icons = {
  open: GitPullRequest,
  draft: GitPullRequestDraft,
  merged: GitMerge,
  closed: GitPullRequestClosed,
};

// A pull request never checked has no state to show, so it gets no icon.
export function PRStatusIcon({ pr, size = 13 }: { pr: PRStatusLike; size?: number }) {
  const key = prStateKey(pr);
  if (key === null) return null;
  const Icon = icons[key];
  return <Icon className={styles.icon} data-state={key} size={size} aria-hidden="true" />;
}
