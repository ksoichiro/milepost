import { objectionLabels } from "../refine/objectionLabels";

// The text the Ask form starts with when the owner asks about a task from the
// header or from a Refine objection.
export function askPrompt(
  task: { display_id: string; title: string },
  objection?: { kind: string; reason: string },
): string {
  const lines = [`Please check ${task.display_id} (${task.title}) against the repository.`];
  if (objection) {
    const label = objectionLabels[objection.kind] ?? objection.kind;
    lines.push(`Refine objection (${label}): ${objection.reason}`);
  }
  return lines.join("\n\n");
}
