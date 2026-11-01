import type { Theme } from "../../lib/preferences";

export type CommandId =
  | "switch-project"
  | "new-task"
  | "new-project"
  | "milestones"
  | "settings"
  | "preferences"
  | "toggle-theme"
  | "auto-start-on"
  | "auto-start-off"
  | "auto-start-clear";

export type Command = {
  id: CommandId;
  label: string;
  // Needs a project in the URL to know where to go.
  scoped: boolean;
  // Offered only while a manual auto start setting is in force.
  needsOverride?: boolean;
};

const all: readonly Command[] = [
  { id: "switch-project", label: "Switch project…", scoped: false },
  { id: "new-task", label: "New task", scoped: true },
  { id: "new-project", label: "New project", scoped: false },
  { id: "milestones", label: "Milestones", scoped: true },
  { id: "settings", label: "Settings", scoped: true },
  { id: "preferences", label: "Preferences", scoped: false },
  { id: "toggle-theme", label: "Toggle theme", scoped: false },
  { id: "auto-start-on", label: "Agent auto start: turn on manually…", scoped: false },
  { id: "auto-start-off", label: "Agent auto start: turn off manually…", scoped: false },
  {
    id: "auto-start-clear",
    label: "Agent auto start: clear manual setting",
    scoped: false,
    needsOverride: true,
  },
];

export function commandsFor(
  prefix: string | undefined,
  text: string,
  overrideActive = false,
): Command[] {
  const needle = text.trim().toLowerCase();
  return all.filter(
    (command) =>
      (!command.scoped || prefix !== undefined) &&
      (!command.needsOverride || overrideActive) &&
      command.label.toLowerCase().includes(needle),
  );
}

const cycle: Record<Theme, Theme> = { system: "light", light: "dark", dark: "system" };

export function nextTheme(theme: Theme): Theme {
  return cycle[theme];
}
