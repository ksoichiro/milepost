// The text the Ask form starts with when the owner asks about a task from the
// header or from a Refine objection.
export function askPrompt(
  task: { display_id: string; title: string },
  objection?: { label: string; reason: string },
  question?: string,
): string {
  const lines = [`Please check ${task.display_id} (${task.title}) against the repository.`];
  if (objection) {
    lines.push(`Refine objection (${objection.label}): ${objection.reason}`);
  }
  if (question !== undefined) {
    // The question is quoted because the list is built from the unsaved text,
    // which can differ from the body the agent reads. The agent explains and
    // compares options first, and fills the blank only once the owner decides.
    lines.push(
      `Open question: ${question}`,
      "Please explain what this question is asking and what the answer would affect, " +
        "then compare the options and recommend one. " +
        "Do not fill in the blank until I decide. " +
        "When I decide, replace it in the description with **label:** answer.",
    );
  }
  return lines.join("\n\n");
}
