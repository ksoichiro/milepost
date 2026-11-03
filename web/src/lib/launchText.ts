import { appUrl } from "./base";
import { copyText } from "./clipboard";
import { getPreferences } from "./preferences";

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

// The example task both template previews in Preferences are filled with.
export function renderSampleLaunchText(template: string): string {
  const sample = { display_id: "MOD-42", title: "Example task" };
  return renderLaunchText(template, sample, appUrl(`/p/MOD/tasks/${sample.display_id}`));
}

export function taskUrl(prefix: string, displayId: string): string {
  return appUrl(`/p/${prefix}/tasks/${displayId}`);
}

export function renderLaunchTextFromPreferences(
  task: { display_id: string; title: string },
  url: string,
): string {
  return renderLaunchText(getPreferences().launchTemplate, task, url);
}

export function copyTaskId(task: { display_id: string }): void {
  void copyText(task.display_id);
}

export function copyLaunchText(task: { display_id: string; title: string; prefix: string }): void {
  void copyText(renderLaunchTextFromPreferences(task, taskUrl(task.prefix, task.display_id)));
}
