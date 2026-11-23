import { TriangleAlert } from "lucide-react";
import styles from "./StartDialog.module.css";

type Props = {
  files: string[];
  confirmed: boolean;
  disabled: boolean;
  onChange(confirmed: boolean): void;
};

// Asks the owner to confirm before merging changes to the files that tell
// agents what to do or what they may do (CLAUDE.md, skills, hooks and the like).
export function InstructionChangesConfirm({ files, confirmed, disabled, onChange }: Props) {
  if (files.length === 0) return null;
  return (
    <div role="group" aria-label="Agent instruction changes" className={styles.field}>
      <p role="alert" className={styles.warning}>
        <TriangleAlert size={14} aria-hidden="true" /> This merge changes files that alter what
        agents are told or allowed to do: {files.join(", ")}
      </p>
      <label>
        <input
          type="checkbox"
          checked={confirmed}
          disabled={disabled}
          onChange={(changeEvent) => onChange(changeEvent.target.checked)}
        />{" "}
        I reviewed these changes and want to merge them
      </label>
    </div>
  );
}
