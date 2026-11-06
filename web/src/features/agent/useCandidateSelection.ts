import { useState } from "react";
import type { FinishCandidate } from "../../api/types";

// Every mergeable pull request starts selected (which also preselects a
// single one); only the boxes the user cleared are remembered.
export function useCandidateSelection(candidates: FinishCandidate[] | undefined) {
  const [cleared, setCleared] = useState<Set<string>>(new Set());
  const mergeable = (candidates ?? []).filter((c) => c.mergeable);
  const selected = mergeable.filter((c) => !cleared.has(c.url)).map((c) => c.url);

  function toggle(url: string) {
    setCleared((current) => {
      const next = new Set(current);
      if (!next.delete(url)) next.add(url);
      return next;
    });
  }

  return { cleared, mergeable, selected, toggle };
}
