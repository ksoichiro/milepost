import { objectionLabels } from "../refine/objectionLabels";

// The text the Ask form starts with when the owner asks about a task from the
// header or from a Refine objection.
export function askPrompt(
  task: { display_id: string; title: string },
  objection?: { kind: string; reason: string },
  question?: string,
): string {
  const lines = [`Please check ${task.display_id} (${task.title}) against the repository.`];
  if (objection) {
    const label = objectionLabels[objection.kind] ?? objection.kind;
    lines.push(`Refine objection (${label}): ${objection.reason}`);
  }
  if (question !== undefined) {
    // The question is quoted because the list is built from the unsaved text,
    // which can differ from the body the agent reads. Open questions are the
    // owner's to answer, so the agent only explains.
    lines.push(
      `Open question: ${question}`,
      "Please explain what this question is asking and what the answer would affect. " +
        "Do not answer it or fill in the blank in the description.",
    );
  }
  return lines.join("\n\n");
}
