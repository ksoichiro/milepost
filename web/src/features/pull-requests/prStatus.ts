// Shared by the task list rows and the task detail. Both shapes (the list's
// pr_badges and the detail's pull_requests) satisfy PRStatusLike.
export type PRStatusLike = {
  number: number;
  state?: string | null;
  is_draft?: boolean;
  checks?: string | null;
  mergeable?: string | null;
  watching?: boolean;
};

export type PRStateKey = "open" | "draft" | "merged" | "closed";
export type CheckMark = "✓" | "✗" | "●";

// null until the first successful check, and for a state a newer server adds.
export function prStateKey(pr: PRStatusLike): PRStateKey | null {
  switch (pr.state) {
    case "OPEN":
      return pr.is_draft ? "draft" : "open";
    case "MERGED":
      return "merged";
    case "CLOSED":
      return "closed";
    default:
      return null;
  }
}

const stateWords: Record<PRStateKey, string> = {
  open: "Open",
  draft: "Draft",
  merged: "Merged",
  closed: "Closed",
};

const checkWords: Record<string, string> = {
  passing: "Checks passing",
  failing: "Checks failing",
  pending: "Checks pending",
};

// Merged and closed pull requests show no CI mark: the result no longer matters.
export function checkMark(pr: PRStatusLike): CheckMark | null {
  const key = prStateKey(pr);
  if (key === null || key === "merged" || key === "closed") return null;
  switch (pr.checks) {
    case "passing":
      return "✓";
    case "failing":
      return "✗";
    case "pending":
      return "●";
    default:
      return null;
  }
}

const mergeWords: Record<string, string> = {
  MERGEABLE: "Mergeable",
  CONFLICTING: "Conflicts",
  UNKNOWN: "Checking mergeability",
};

export function prWords(pr: PRStatusLike, { glyphs }: { glyphs: boolean }): string {
  const key = prStateKey(pr);
  if (key === null) return "";
  const words = [stateWords[key]];
  if (key === "open" || key === "draft") {
    const check = pr.checks == null ? undefined : checkWords[pr.checks];
    if (check !== undefined) {
      const mark = checkMark(pr);
      words.push(glyphs && mark !== null ? `${mark} ${check}` : check);
    }
    const merge = pr.mergeable == null ? undefined : mergeWords[pr.mergeable];
    if (merge !== undefined) words.push(merge);
  }
  return words.join(" · ");
}
