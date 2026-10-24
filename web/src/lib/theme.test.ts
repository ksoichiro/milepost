import { afterEach, expect, test } from "vitest";
import { applyTheme } from "./theme";

afterEach(() => {
  document.documentElement.removeAttribute("data-theme");
});

test("appliesDataThemeForExplicitChoiceOnly", () => {
  const root = document.documentElement;

  applyTheme("dark");
  expect(root).toHaveAttribute("data-theme", "dark");

  applyTheme("light");
  expect(root).toHaveAttribute("data-theme", "light");

  // "system" must leave the attribute off so tokens.css follows the OS.
  applyTheme("system");
  expect(root).not.toHaveAttribute("data-theme");
});
