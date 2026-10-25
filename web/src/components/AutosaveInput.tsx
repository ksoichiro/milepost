import { useState } from "react";
import { useAutosave } from "../lib/useAutosave";

type Props = {
  label: string;
  value: string;
  save(value: string): Promise<void>;
  multiline?: boolean;
  // An empty value is never sent when the field is required.
  required?: boolean;
  className?: string;
  placeholder?: string;
};

// A text field that keeps the user's draft and saves it after a pause.
export function AutosaveInput({
  label,
  value,
  save,
  multiline,
  required,
  className,
  placeholder,
}: Props) {
  const [draft, setDraft] = useState(value);
  const trimmed = draft.trim();
  const { status } = useAutosave(trimmed, save, {
    enabled: !required || trimmed !== "",
    baseline: value,
  });

  // Follow the server (another tab, an agent) only while nothing of ours is
  // pending, so typing is never overwritten. Adjusting state during render
  // avoids a flash of stale text.
  const [seen, setSeen] = useState(value);
  if (seen !== value) {
    setSeen(value);
    if (status === "idle" || status === "saved") setDraft(value);
  }

  const shared = {
    className,
    "aria-label": label,
    value: draft,
    required,
    placeholder,
  };
  return multiline ? (
    <textarea {...shared} rows={3} onChange={(changed) => setDraft(changed.target.value)} />
  ) : (
    <input {...shared} onChange={(changed) => setDraft(changed.target.value)} />
  );
}
