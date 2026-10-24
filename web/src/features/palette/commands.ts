import type { Theme } from "../../lib/preferences";

export type CommandId =
  | "switch-project"
  | "new-task"
  | "new-project"
  | "milestones"
  | "settings"
  | "preferences"
  | "toggle-theme";

export type Command = {
  id: CommandId;
  label: string;
  // Needs a project in the URL to know where to go.
  scoped: boolean;
};

const all: readonly Command[] = [
  { id: "switch-project", label: "Switch project…", scoped: false },
  { id: "new-task", label: "New task", scoped: true },
  { id: "new-project", label: "New project", scoped: false },
  { id: "milestones", label: "Milestones", scoped: true },
  { id: "settings", label: "Settings", scoped: true },
  { id: "preferences", label: "Preferences", scoped: false },
  { id: "toggle-theme", label: "Toggle theme", scoped: false },
];

export function commandsFor(prefix: string | undefined, text: string): Command[] {
  const needle = text.trim().toLowerCase();
  return all.filter(
    (command) =>
      (!command.scoped || prefix !== undefined) && command.label.toLowerCase().includes(needle),
  );
}

const cycle: Record<Theme, Theme> = { system: "light", light: "dark", dark: "system" };

export function nextTheme(theme: Theme): Theme {
  return cycle[theme];
}
