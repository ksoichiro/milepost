import { afterEach, expect, test } from "vitest";
import { applyFonts, applyFontStylesheets, fontStack, googleFontFamily, webFontUrl } from "./fonts";
import { getFontStatus, resetFontStatus } from "./fontStatus";

afterEach(() => {
  document.documentElement.removeAttribute("style");
  for (const link of document.querySelectorAll("link[data-milepost-font]")) link.remove();
  resetFontStatus();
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

test("googleFontFamilyReadsTheFirstFamilyOfAGoogleFontsUrl", () => {
  expect(googleFontFamily("https://fonts.googleapis.com/css2?family=M+PLUS+1p&display=swap")).toBe(
    "M PLUS 1p",
  );
  expect(
    googleFontFamily(
      "https://fonts.googleapis.com/css2?family=Noto+Sans+JP:wght@400;700&family=Inter",
    ),
  ).toBe("Noto Sans JP");
  expect(googleFontFamily("https://fonts.googleapis.com/css?family=Roboto%7CInter")).toBe("Roboto");
  expect(googleFontFamily("https://fonts.example/sans.css?family=Inter")).toBeNull();
  expect(googleFontFamily("https://fonts.googleapis.com/css2?display=swap")).toBeNull();
  expect(googleFontFamily("")).toBeNull();
});

test("applyFontsUsesTheFamilyOfAGoogleFontsUrlWhenTheNameIsEmpty", () => {
  const style = document.documentElement.style;
  const url = "https://fonts.googleapis.com/css2?family=M+PLUS+1p&display=swap";

  applyFonts({ fontSans: "", fontMono: "", fontSize: 14, fontSansUrl: url, fontMonoUrl: "" });
  expect(style.getPropertyValue("--font-sans")).toBe('"M PLUS 1p", var(--font-sans-default)');
  expect(style.getPropertyValue("--font-mono")).toBe("");

  // A typed name wins over the URL.
  applyFonts({ fontSans: "Inter", fontMono: "", fontSize: 14, fontSansUrl: url, fontMonoUrl: "" });
  expect(style.getPropertyValue("--font-sans")).toBe('"Inter", var(--font-sans-default)');
});

const sansUrl = "https://fonts.example/sans.css";
const monoUrl = "https://fonts.example/mono.css";

function slotLink(slot: string): HTMLLinkElement | null {
  return document.head.querySelector(`link[data-milepost-font="${slot}"]`);
}

test("webFontUrlAcceptsOnlyHttps", () => {
  expect(webFontUrl(" https://fonts.googleapis.com/css2?family=Noto+Sans+JP&display=swap ")).toBe(
    "https://fonts.googleapis.com/css2?family=Noto+Sans+JP&display=swap",
  );
  for (const bad of [
    "http://x.test/a.css",
    "javascript:alert(1)",
    "data:text/css,a{}",
    "not a url",
    "",
    "https://x.test/" + "a".repeat(2049 - "https://x.test/".length),
  ]) {
    expect(webFontUrl(bad)).toBeNull();
  }
});

test("applyFontStylesheetsCreatesOneLinkPerSlot", () => {
  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: monoUrl });

  expect(document.querySelectorAll("link[data-milepost-font]")).toHaveLength(2);
  for (const [slot, url] of [
    ["sans", sansUrl],
    ["mono", monoUrl],
  ] as const) {
    const link = slotLink(slot);
    expect(link?.getAttribute("rel")).toBe("stylesheet");
    expect(link?.getAttribute("crossorigin")).toBe("anonymous");
    expect(link?.getAttribute("href")).toBe(url);
    expect(getFontStatus(slot)).toBe("loading");
  }
});

test("applyFontStylesheetsIsIdempotent", () => {
  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: monoUrl });
  const sans = slotLink("sans");
  const mono = slotLink("mono");

  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: monoUrl });

  expect(document.querySelectorAll("link[data-milepost-font]")).toHaveLength(2);
  expect(slotLink("sans")).toBe(sans);
  expect(slotLink("mono")).toBe(mono);
});

test("applyFontStylesheetsReplacesAChangedUrl", () => {
  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: "" });
  const old = slotLink("sans");
  slotLink("sans")?.dispatchEvent(new Event("load"));
  expect(getFontStatus("sans")).toBe("loaded");

  applyFontStylesheets({ fontSansUrl: "https://fonts.example/other.css", fontMonoUrl: "" });

  expect(slotLink("sans")).not.toBe(old);
  expect(slotLink("sans")?.getAttribute("href")).toBe("https://fonts.example/other.css");
  expect(getFontStatus("sans")).toBe("loading");
});

test("applyFontStylesheetsReloadsASameUrlThatFailed", () => {
  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: "" });
  const failed = slotLink("sans");
  failed?.dispatchEvent(new Event("error"));
  expect(getFontStatus("sans")).toBe("error");

  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: "" });

  expect(slotLink("sans")).not.toBe(failed);
  expect(document.querySelectorAll("link[data-milepost-font]")).toHaveLength(1);
  expect(getFontStatus("sans")).toBe("loading");
  slotLink("sans")?.dispatchEvent(new Event("load"));
  expect(getFontStatus("sans")).toBe("loaded");
});

test("applyFontStylesheetsRemovesEmptyAndUnusableUrls", () => {
  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: monoUrl });

  applyFontStylesheets({ fontSansUrl: "", fontMonoUrl: "http://x.test/a.css" });

  expect(document.querySelectorAll("link[data-milepost-font]")).toHaveLength(0);
  expect(getFontStatus("sans")).toBe("idle");
  expect(getFontStatus("mono")).toBe("idle");
});

test("loadAndErrorEventsSetStatus", () => {
  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: monoUrl });

  slotLink("sans")?.dispatchEvent(new Event("load"));
  slotLink("mono")?.dispatchEvent(new Event("error"));

  expect(getFontStatus("sans")).toBe("loaded");
  expect(getFontStatus("mono")).toBe("error");
});

test("eventsFromAReplacedLinkAreIgnored", () => {
  applyFontStylesheets({ fontSansUrl: sansUrl, fontMonoUrl: "" });
  const old = slotLink("sans");

  applyFontStylesheets({ fontSansUrl: "https://fonts.example/other.css", fontMonoUrl: "" });
  old?.dispatchEvent(new Event("error"));

  expect(getFontStatus("sans")).toBe("loading");
});
