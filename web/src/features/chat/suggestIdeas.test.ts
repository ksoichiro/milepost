import { expect, test } from "vitest";
import { DIRECTIONS, ideasPrompt, ideaCount } from "./suggestIdeas";

test("offersTheSevenDirectionsAndSurpriseMeLast", () => {
  expect(DIRECTIONS.map((direction) => direction.label)).toEqual([
    "New features",
    "Usability",
    "Refactoring / tech debt",
    "Tests / quality",
    "Performance",
    "Docs",
    "Surprise me",
  ]);
});

test("promptNamesTheDirectionOnItsFirstLineForTheChatTitle", () => {
  const prompt = ideasPrompt("usability", () => 0);
  expect(prompt.split("\n")[0]).toBe("Suggest ideas: Usability");
});

test("promptLimitsTheCountAndForbidsCreatingTasks", () => {
  const prompt = ideasPrompt("tests", () => 0);
  expect(prompt).toContain(`exactly ${ideaCount} ideas`);
  expect(prompt).toMatch(/Do not create tasks/);
  expect(prompt).toMatch(/already (registered|implemented)/);
  expect(prompt).toMatch(/not .*every file|do not read .*every file/i);
});

test("promptAsksWhichIdeasToTurnIntoTasksWithAMultiSelectQuestion", () => {
  const prompt = ideasPrompt("tests", () => 0);
  expect(prompt).toContain("AskUserQuestion");
  expect(prompt).toContain("multiSelect: true");
  expect(prompt).toMatch(/one option per idea/);
  expect(prompt).toMatch(/in full in your reply text first/);
  expect(prompt.indexOf("in full in your reply text")).toBeLessThan(
    prompt.indexOf("call AskUserQuestion"),
  );
  expect(prompt).toMatch(/Create only the ideas the owner selects/);
});

test("surpriseMeResolvesToAConcreteDirection", () => {
  const concrete = DIRECTIONS.filter((direction) => direction.id !== "surprise");
  concrete.forEach((direction, index) => {
    // pick maps the index to the same position in the list of concrete directions.
    const prompt = ideasPrompt("surprise", () => index / concrete.length);
    expect(prompt.split("\n")[0]).toBe(`Suggest ideas: ${direction.label} (picked at random)`);
    expect(prompt).toContain(direction.focus);
  });
});

test("promptMakesEveryIdeaNameTheScreenOrCommandItIsAbout", () => {
  for (const direction of DIRECTIONS) {
    const prompt = ideasPrompt(direction.id, () => 0);
    expect(prompt).toMatch(/Open each idea by naming .*screen, view, command or flow/);
    expect(prompt).toMatch(/never a bare generic word such as "the list"/);
    expect(prompt).toMatch(/has not read the code/);
  }
});
