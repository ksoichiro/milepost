import type { FinishCandidate } from "../../api/types";

// With the local-merge integration a candidate is a recorded branch, not a
// pull request: the server marks it with a "branch:" URL and number 0.
export function isBranchCandidate(candidate: Pick<FinishCandidate, "url">): boolean {
  return candidate.url.startsWith("branch:");
}

export function candidateLabel(
  candidate: Pick<FinishCandidate, "url" | "number" | "title">,
): string {
  return isBranchCandidate(candidate)
    ? `Branch ${candidate.title}`
    : `#${candidate.number} ${candidate.title}`;
}
