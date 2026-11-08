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

test("syncsThemeColorMetaWithExplicitChoice", () => {
  const find = () => document.head.querySelector<HTMLMetaElement>("meta[data-fuda-theme-color]");

  applyTheme("dark");
  expect(find()?.content).toBe("#16181b");

  applyTheme("light");
  expect(document.head.querySelectorAll("meta[data-fuda-theme-color]")).toHaveLength(1);
  expect(find()?.content).toBe("#ffffff");

  // "system" removes the override so the media-based metas apply again.
  applyTheme("system");
  expect(find()).toBeNull();
});
