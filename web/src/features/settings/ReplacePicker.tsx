import { useState } from "react";
import styles from "./SettingsScreen.module.css";

type Props = {
  options: { id: string; name: string }[];
  busy: boolean;
  onConfirm(replaceWith: string): void;
  onCancel(): void;
};

export function ReplacePicker({ options, busy, onConfirm, onCancel }: Props) {
  const [choice, setChoice] = useState(options[0]?.id ?? "");
  return (
    <div className={styles.picker} role="group" aria-label="Move tasks before deleting">
      <p className={styles.pickerText}>Tasks still use this item.</p>
      <select
        className={styles.select}
        aria-label="Move tasks to"
        value={choice}
        onChange={(changed) => setChoice(changed.target.value)}
      >
        {options.map((option) => (
          <option key={option.id} value={option.id}>
            {option.name}
          </option>
        ))}
      </select>
      <button
        type="button"
        className={styles.danger}
        disabled={busy || choice === ""}
        onClick={() => onConfirm(choice)}
      >
        Delete and move
      </button>
      <button type="button" className={styles.button} onClick={onCancel}>
        Cancel
      </button>
    </div>
  );
}
