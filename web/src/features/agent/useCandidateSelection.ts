import { useState } from "react";
import type { FinishCandidate } from "../../api/types";

// Every mergeable pull request starts selected (which also preselects a
// single one); only the boxes the user cleared are remembered.
export function useCandidateSelection(candidates: FinishCandidate[] | undefined) {
  const [cleared, setCleared] = useState<Set<string>>(new Set());
  const [confirmed, setConfirmed] = useState(false);
  const mergeable = (candidates ?? []).filter((c) => c.mergeable);
  const chosen = mergeable.filter((c) => !cleared.has(c.url));
  const selected = chosen.map((c) => c.url);
  // Files of the chosen candidates that change what agents are told or allowed
  // to do. Merging them needs the owner's explicit confirmation.
  const instructionFiles = chosen.flatMap((c) => c.instruction_files ?? []);
  const confirmNeeded = instructionFiles.length > 0;

  function toggle(url: string) {
    // The confirmation covered the files that were chosen then.
    setConfirmed(false);
    setCleared((current) => {
      const next = new Set(current);
      if (!next.delete(url)) next.add(url);
      return next;
    });
  }

  return {
    cleared,
    mergeable,
    selected,
    toggle,
    instructionFiles,
    confirmNeeded,
    confirmed,
    setConfirmed,
    // False while the owner still has to confirm; the button waits for it.
    confirmReady: !confirmNeeded || confirmed,
  };
}
