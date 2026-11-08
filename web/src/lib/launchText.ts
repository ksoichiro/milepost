import { appUrl } from "./base";
import { copyText } from "./clipboard";

// What Start agent uses for a project without a Launch template.
export const DEFAULT_LAUNCH_TEMPLATE = "{id} をやって";

// One pass over the template, so a title that happens to contain "{id}" is
// printed as written instead of being expanded again.
export function renderLaunchText(
  template: string,
  task: { display_id: string; title: string },
  url: string,
): string {
  const values: Record<string, string> = { id: task.display_id, title: task.title, url };
  return template.replace(/\{(id|title|url)\}/g, (_match, name: string) => values[name] ?? "");
}

// The example task the template previews (project settings, Preferences) are filled with.
export function renderSampleLaunchText(template: string): string {
  const sample = { display_id: "MOD-42", title: "Example task" };
  return renderLaunchText(template, sample, appUrl(`/p/MOD/tasks/${sample.display_id}`));
}

export function taskUrl(prefix: string, displayId: string): string {
  return appUrl(`/p/${prefix}/tasks/${displayId}`);
}

// An empty template means the project has none set.
export function renderProjectLaunchText(
  template: string | undefined,
  task: { display_id: string; title: string },
  url: string,
): string {
  return renderLaunchText(template || DEFAULT_LAUNCH_TEMPLATE, task, url);
}

export function copyTaskId(task: { display_id: string }): void {
  void copyText(task.display_id);
}
