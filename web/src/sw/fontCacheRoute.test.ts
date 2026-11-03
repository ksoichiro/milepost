import { expect, test } from "vitest";
import { cachedFontFile, cachedFontStylesheet } from "./fontCacheRoute";

// The matchers read only request.method and request.destination, and the
// test runtime's Request cannot set destination, so pass plain objects.
function call(
  matcher: (o: { url: URL; request: Request }) => boolean,
  href: string,
  destination: string,
  method = "GET",
): boolean {
  return matcher({ url: new URL(href), request: { method, destination } as Request });
}

test("crossOriginStylesheetsMatch", () => {
  const href = "https://fonts.googleapis.com/css2?family=Inter";
  expect(call(cachedFontStylesheet, href, "style")).toBe(true);
  expect(call(cachedFontFile, href, "style")).toBe(false);
});

test("crossOriginFontFilesMatch", () => {
  const href = "https://fonts.gstatic.com/s/inter/v1/a.woff2";
  expect(call(cachedFontFile, href, "font")).toBe(true);
  expect(call(cachedFontStylesheet, href, "font")).toBe(false);
});

test("sameOriginAssetsDoNotMatch", () => {
  const css = new URL("assets/a.css", self.location.href).href;
  const font = new URL("assets/a.woff2", self.location.href).href;
  expect(call(cachedFontStylesheet, css, "style")).toBe(false);
  expect(call(cachedFontFile, css, "style")).toBe(false);
  expect(call(cachedFontStylesheet, font, "font")).toBe(false);
  expect(call(cachedFontFile, font, "font")).toBe(false);
});

test("otherDestinationsAndWritesDoNotMatch", () => {
  for (const destination of ["script", "image", "document"]) {
    const href = "https://example.com/x";
    expect(call(cachedFontStylesheet, href, destination)).toBe(false);
    expect(call(cachedFontFile, href, destination)).toBe(false);
  }
  expect(call(cachedFontStylesheet, "https://example.com/a.css", "style", "POST")).toBe(false);
  expect(call(cachedFontFile, "https://example.com/a.woff2", "font", "POST")).toBe(false);
});
