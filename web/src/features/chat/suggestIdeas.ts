// Built-in prompts for "Suggest ideas": one direction, a fixed number of ideas,
// and no task created until the owner selects ideas in an AskUserQuestion card (design: suggest ideas 2).

export type DirectionId =
  "features" | "usability" | "refactoring" | "tests" | "performance" | "docs" | "surprise";

export type Direction = { id: DirectionId; label: string; focus: string };

export const ideaCount = 3;

const features: Direction = {
  id: "features",
  label: "New features",
  focus: "new features: extensions of what exists, or areas nothing covers yet",
};

export const DIRECTIONS: readonly Direction[] = [
  features,
  {
    id: "usability",
    label: "Usability",
    focus: "usability: making existing screens, commands and flows easier to use",
  },
  {
    id: "refactoring",
    label: "Refactoring / tech debt",
    focus: "refactoring and tech debt: structure to tidy up, duplication, outdated patterns",
  },
  {
    id: "tests",
    label: "Tests / quality",
    focus: "tests and quality: untested behavior, flaky tests and their causes, quality gaps",
  },
  {
    id: "performance",
    label: "Performance",
    focus: "performance: slow work and heavy resource use",
  },
  {
    id: "docs",
    label: "Docs",
    focus: "documentation: missing or outdated README, design documents and usage guides",
  },
  { id: "surprise", label: "Surprise me", focus: "" },
];

// random: injectable so a test can choose the direction "Surprise me" lands on.
export function ideasPrompt(id: DirectionId, random: () => number = Math.random): string {
  let direction = DIRECTIONS.find((candidate) => candidate.id === id) ?? features;
  let picked = false;
  if (direction.id === "surprise") {
    const concrete = DIRECTIONS.filter((candidate) => candidate.id !== "surprise");
    direction =
      concrete[Math.min(Math.floor(random() * concrete.length), concrete.length - 1)] ?? features;
    picked = true;
  }
  // The first line becomes the chat's title, so it says what was asked.
  return [
    `Suggest ideas: ${direction.label}${picked ? " (picked at random)" : ""}`,
    "",
    `Suggest what to do next in this project, limited to ${direction.focus}. Stay inside this direction.`,
    "",
    "- Start from the directory layout, the README, the design documents and the task list, then read only the files an idea needs. Do not read every file.",
    "- Read the project's tasks, open and done, and the git history. Leave out anything already registered or already implemented.",
    `- Give exactly ${ideaCount} ideas, best first. For each: what to do, why it is worth doing now, and a rough size, in 1 to 3 lines.`,
    // The owner asks vaguely on purpose and the agent answers from what it read, so without
    // this line the ideas drop the context it found and say just "the list".
    '- Open each idea by naming the screen, view, command or flow it is about by its name in the product (for example "the list in the Tasks view" or the `milepost task` command), never a bare generic word such as "the list", "the screen" or "the command". When you describe how things work now, name where in the same way. The owner reads only this chat and has not read the code, so do not leave out what you learned while looking.',
    `- Write all ${ideaCount} ideas out in full in your reply text first, as a numbered list. The owner reads them there. The question card is only for choosing, so it must never be the only place an idea is described.`,
    "- Do not create tasks while suggesting.",
    `- Only after that text, call AskUserQuestion once, with multiSelect: true and one option per idea (the idea's short heading, best first), asking which ideas to turn into tasks. Do not ask this in plain text.`,
    "- Create only the ideas the owner selects, following your usual task creation rules. If they pick none, create nothing.",
  ].join("\n");
}
