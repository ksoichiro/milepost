import { TriangleAlert } from "lucide-react";
import type { FinishCandidate } from "../../api/types";
import { candidateLabel } from "./candidateLabel";
import styles from "./StartDialog.module.css";
import local from "./CandidateList.module.css";

type Props = {
  candidates: FinishCandidate[];
  cleared: Set<string>;
  disabled: boolean;
  onToggle(url: string): void;
};

// The pull request (or branch) checklist shared by the finish and merge dialogs.
export function CandidateList({ candidates, cleared, disabled, onToggle }: Props) {
  return (
    <ul className={local.list}>
      {candidates.map((pr) => (
        <li key={pr.url} className={local.row}>
          <label className={local.label}>
            <input
              type="checkbox"
              checked={pr.mergeable && !cleared.has(pr.url)}
              disabled={!pr.mergeable || disabled}
              onChange={() => onToggle(pr.url)}
            />
            <span>{candidateLabel(pr)}</span>
          </label>
          {!pr.mergeable && pr.reason !== "" && <span className={styles.error}>{pr.reason}</span>}
          {pr.mergeable && (pr.instruction_files ?? []).length > 0 && (
            <span className={styles.warning}>
              <TriangleAlert size={14} aria-hidden="true" /> Changes agent instructions
            </span>
          )}
          {pr.auto_merge && (
            <span className={`${styles.muted} ${local.autoMerge}`}>
              Auto-merge: {pr.auto_merge.reason}
            </span>
          )}
        </li>
      ))}
    </ul>
  );
}
