import type { Theme } from "../../lib/preferences";
import { preferenceSections } from "../preferences/sections";

export type CommandId =
  | "switch-project"
  | "new-task"
  | "add-to-inbox"
  | "new-project"
  | "milestones"
  | "labels"
  | "branches"
  | "merged"
  | "ask"
  | "suggest-ideas"
  | "review"
  | "help"
  | "open-chat"
  | "saved-filter"
  | "settings"
  | "disk"
  | "terminal"
  | "preferences"
  | "preferences-section"
  | "toggle-theme"
  | "shortcuts"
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
  // Offered only when a project is flagged as the inbox.
  needsInbox?: boolean;
  needsReview?: boolean;
  // Hidden when the project turned Merged review off.
  needsMergedReview?: boolean;
  needsTerminal?: boolean;
  // The chat an "open-chat" command opens.
  sessionId?: string;
  // The Preferences section a "preferences-section" command scrolls to.
  section?: string;
  // The query a "saved-filter" command puts in the task list filter.
  query?: string;
  // A saved AI search that runs the AI again: its condition and filter ID.
  aiText?: string;
  savedFilterId?: string;
};

// Enough to get back to the chats in hand while nothing is typed; once the
// owner types, every chat is searchable so an older one is not out of reach.
export const recentChatCount = 3;

const all: readonly Command[] = [
  { id: "switch-project", label: "Switch project…", scoped: false },
  { id: "new-task", label: "New task", scoped: true },
  { id: "add-to-inbox", label: "Add to inbox", scoped: false, needsInbox: true },
  { id: "new-project", label: "New project", scoped: false },
  { id: "milestones", label: "Milestones", scoped: true },
  { id: "labels", label: "Go to Labels", scoped: true },
  { id: "branches", label: "Show branch status", scoped: true },
  { id: "merged", label: "Show merged changes", scoped: true, needsMergedReview: true },
  { id: "ask", label: "Ask about this project", scoped: true },
  { id: "suggest-ideas", label: "Suggest ideas for this project", scoped: true },
  { id: "review", label: "Review this task's changes", scoped: true, needsReview: true },
  { id: "help", label: "Ask about milepost", scoped: false },
  { id: "settings", label: "Settings", scoped: true },
  { id: "terminal", label: "Open terminal", scoped: true, needsTerminal: true },
  { id: "disk", label: "Disk", scoped: false },
  { id: "preferences", label: "Preferences", scoped: false },
  { id: "toggle-theme", label: "Toggle theme", scoped: false },
  { id: "shortcuts", label: "Keyboard shortcuts", scoped: false },
  { id: "auto-start-on", label: "Agent auto start: turn on manually…", scoped: false },
  { id: "auto-start-off", label: "Agent auto start: turn off manually…", scoped: false },
  {
    id: "auto-start-clear",
    label: "Agent auto start: clear manual setting",
    scoped: false,
    needsOverride: true,
  },
];

// chats: the current project's, newest activity first. The most recent few
// follow "Ask about this project", or every chat that matches the typed text.
export function commandsFor(
  prefix: string | undefined,
  text: string,
  overrideActive = false,
  chats: readonly { id: string; title: string }[] = [],
  hasInbox = false,
  canReview = false,
  savedFilters: readonly {
    id: string;
    name: string;
    query: string;
    text?: string;
    judge?: boolean;
  }[] = [],
  mergedReview = true,
  updaterConfigured = true,
  terminals = false,
): Command[] {
  const needle = text.trim().toLowerCase();
  const chatCommands: Command[] = chats
    .slice(0, needle === "" ? recentChatCount : undefined)
    .map((chat) => ({
      id: "open-chat",
      label: `Open chat: ${chat.title}`,
      scoped: true,
      sessionId: chat.id,
    }));
  const filterCommands: Command[] = savedFilters.map((filter) => ({
    id: "saved-filter",
    label: `Filter: ${filter.name}`,
    scoped: true,
    query: filter.query,
    ...(filter.judge === true && { aiText: filter.text ?? "", savedFilterId: filter.id }),
  }));
  const sectionCommands: Command[] = preferenceSections
    .filter((section) => section.id !== "update" || updaterConfigured)
    .map((section) => ({
      id: "preferences-section",
      label: `Preferences: ${section.label}`,
      scoped: false,
      section: section.id,
    }));
  const withChats = all.flatMap((command) => {
    if (command.id === "ask") return [command, ...chatCommands];
    if (command.id === "preferences") return [command, ...sectionCommands];
    return [command];
  });
  withChats.push(...filterCommands);
  return withChats.filter(
    (command) =>
      (!command.scoped || prefix !== undefined) &&
      (!command.needsOverride || overrideActive) &&
      (!command.needsInbox || hasInbox) &&
      (!command.needsReview || canReview) &&
      (!command.needsTerminal || terminals) &&
      (!command.needsMergedReview || mergedReview) &&
      command.label.toLowerCase().includes(needle),
  );
}

const cycle: Record<Theme, Theme> = { system: "light", light: "dark", dark: "system" };

export function nextTheme(theme: Theme): Theme {
  return cycle[theme];
}
