import { useEffect } from "react";
import { applyFontStylesheets } from "./fonts";

// A half-typed "https://f" is already a valid URL, so applying on every
// keystroke would fetch a stylesheet per character. Waiting for the value to
// settle keeps it to one request.
export function useFontStylesheets(
  { fontSansUrl, fontMonoUrl }: { fontSansUrl: string; fontMonoUrl: string },
  delayMs = 500,
): void {
  useEffect(() => {
    const timer = setTimeout(() => applyFontStylesheets({ fontSansUrl, fontMonoUrl }), delayMs);
    return () => clearTimeout(timer);
  }, [fontSansUrl, fontMonoUrl, delayMs]);
}
