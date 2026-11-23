import type { MergeMethod } from "../../api/types";
import { useProjects, useSettings } from "../../api/queries";
import { Select } from "../../components/Select";
import styles from "./StartDialog.module.css";

const mergeMethodLabels: Record<string, string> = {
  merge: "Merge commit",
  squash: "Squash and merge",
  rebase: "Rebase and merge",
};

const mergeMethodDescriptions: Record<string, string> = {
  merge: "Keeps every commit and adds a merge commit",
  squash: "Combines the branch into one commit",
  rebase: "Replays the commits without a merge commit",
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
      <Select
        className={styles.fill}
        value={value}
        disabled={disabled}
        onChange={(next) => onChange(next as "" | MergeMethod)}
        options={[
          {
            value: "",
            label: "Default",
            description: `Currently: ${mergeMethodLabels[effective] ?? effective}`,
          },
          ...Object.entries(mergeMethodLabels).map(([method, label]) => ({
            value: method,
            label,
            description: mergeMethodDescriptions[method],
          })),
        ]}
      />
    </label>
  );
}
