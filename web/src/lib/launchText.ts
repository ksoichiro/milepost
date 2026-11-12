import { appUrl } from "./base";
import { copyText } from "./clipboard";

// One pass over the template, so a title that happens to contain "{id}" is
// printed as written instead of being expanded again.
export function renderLaunchText(
  template: string,
  task: { display_id: string; title: string },
  url: string,
  language: string,
): string {
  const values: Record<string, string> = { id: task.display_id, title: task.title, url, language };
  return template.replace(
    /\{(id|title|url|language)\}/g,
    (_match, name: string) => values[name] ?? "",
  );
}

// The agent instructions of the task's work kinds, in the project's order,
// joined by blank lines. internal/model.AgentWorkKindInstructions builds the
// same text for automatic starts.
export function workKindInstructions(
  kinds: ReadonlyArray<{ name: string; agent_instructions: string }>,
  projectKinds: ReadonlyArray<string>,
  taskLabels: ReadonlyArray<string>,
): string {
  const parts: string[] = [];
  for (const name of projectKinds) {
    const lower = name.toLowerCase();
    if (!taskLabels.some((label) => label.toLowerCase() === lower)) continue;
    for (const kind of kinds) {
      if (kind.name.toLowerCase() === lower && kind.agent_instructions !== "") {
        parts.push(kind.agent_instructions);
      }
    }
  }
  return parts.join("\n\n");
}

// Adds the instructions after the rendered template, as automatic starts do.
export function appendWorkKindInstructions(prompt: string, instructions: string): string {
  if (instructions === "") return prompt;
  return `${prompt.replace(/\n+$/, "")}\n\n${instructions}`;
}

// The example task the template previews (project settings, Preferences) are filled with.
export function renderSampleLaunchText(template: string, language: string): string {
  const sample = { display_id: "MOD-42", title: "Example task" };
  return renderLaunchText(template, sample, appUrl(`/p/MOD/tasks/${sample.display_id}`), language);
}

export function taskUrl(prefix: string, displayId: string): string {
  return appUrl(`/p/${prefix}/tasks/${displayId}`);
}

export function copyTaskId(task: { display_id: string }): void {
  void copyText(task.display_id);
}
