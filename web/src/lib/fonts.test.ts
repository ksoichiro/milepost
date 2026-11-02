import { afterEach, expect, test } from "vitest";
import { applyFonts, fontStack } from "./fonts";

afterEach(() => {
  document.documentElement.removeAttribute("style");
});

test("fontStackQuotesNamesAndKeepsGenericKeywords", () => {
  expect(fontStack("Inter, 'Hiragino Sans', sans-serif")).toBe(
    '"Inter", "Hiragino Sans", sans-serif',
  );
});

test("fontStackDropsEmptyAndUnsafeEntries", () => {
  expect(fontStack("")).toBeNull();
  expect(fontStack(" , ")).toBeNull();
  // A value must not be able to close the declaration and add its own.
  expect(fontStack("Inter; color: red, Fira Code")).toBe('"Fira Code"');
});

test("applyFontsSetsTokensOnRoot", () => {
  const style = document.documentElement.style;

  applyFonts({ fontSans: "Inter", fontMono: "Fira Code", fontSize: 16 });
  expect(style.getPropertyValue("--font-sans")).toBe('"Inter", var(--font-sans-default)');
  expect(style.getPropertyValue("--font-mono")).toBe('"Fira Code", var(--font-mono-default)');
  expect(style.getPropertyValue("--font-scale")).toBe(String(16 / 14));
});

test("applyFontsRemovesTokensForDefaults", () => {
  applyFonts({ fontSans: "Inter", fontMono: "Fira Code", fontSize: 16 });
  applyFonts({ fontSans: "", fontMono: "", fontSize: 14 });

  const style = document.documentElement.style;
  expect(style.getPropertyValue("--font-sans")).toBe("");
  expect(style.getPropertyValue("--font-mono")).toBe("");
  expect(style.getPropertyValue("--font-scale")).toBe("");
});
