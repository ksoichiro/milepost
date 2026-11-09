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
