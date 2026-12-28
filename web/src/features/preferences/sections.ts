// The sections of the Preferences screen in page order. `id` is the URL hash
// (`/preferences#server`) and the id of the section element, so the jump list,
// the palette and a pasted link all use the same name.
export const preferenceSections = [
  { id: "help", label: "Help" },
  { id: "browser", label: "This browser" },
  { id: "server", label: "Server" },
  { id: "work-kinds", label: "Work kinds" },
  { id: "runners", label: "Runners" },
  { id: "binaries", label: "Claude Code and Codex" },
  { id: "update", label: "Server update" },
] as const;

export type PreferenceSectionId = (typeof preferenceSections)[number]["id"];
