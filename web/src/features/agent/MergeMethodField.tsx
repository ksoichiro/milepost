import type { MergeMethod } from "../../api/types";
import { useProjects, useSettings } from "../../api/queries";
import styles from "./StartDialog.module.css";

const mergeMethodLabels: Record<string, string> = {
  merge: "Merge commit",
  squash: "Squash and merge",
  rebase: "Rebase and merge",
};

type Props = {
  taskId: string;
  // "" keeps the project's or the server's method; the request then omits it.
  value: "" | MergeMethod;
  onChange(value: "" | MergeMethod): void;
  disabled?: boolean;
};

// The merge method of one Merge or Merge and finish. The first option names
// the method that applies without a choice (project, else Preferences, else
// merge), so the owner sees what the default does before overriding it.
export function MergeMethodField({ taskId, value, onChange, disabled }: Props) {
  const prefix = taskId.split("-")[0] ?? "";
  const project = useProjects().data?.find((p) => p.prefix === prefix);
  const settings = useSettings().data;
  const effective = project?.merge_method || settings?.merge_method || "merge";
  return (
    <label className={styles.field}>
      Merge method
      <select
        className={styles.control}
        value={value}
        disabled={disabled}
        onChange={(changed) => onChange(changed.target.value as "" | MergeMethod)}
      >
        <option value="">Default ({mergeMethodLabels[effective] ?? effective})</option>
        {Object.entries(mergeMethodLabels).map(([method, label]) => (
          <option key={method} value={method}>
            {label}
          </option>
        ))}
      </select>
    </label>
  );
}
