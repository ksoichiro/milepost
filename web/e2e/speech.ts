import type { Page } from "@playwright/test";

// Headless Chromium has no speech service, so the page gets a stand-in that
// "hears" the given words as soon as dictation starts.
export async function fakeSpeech(page: Page, words: string): Promise<void> {
  await page.addInitScript((spoken) => {
    class FakeRecognition {
      onresult: ((event: unknown) => void) | null = null;
      onend: (() => void) | null = null;
      start() {
        setTimeout(() => this.onresult?.({ results: [[{ transcript: spoken }]] }), 20);
      }
      stop() {
        this.onend?.();
      }
      abort() {}
    }
    (window as unknown as { SpeechRecognition: unknown }).SpeechRecognition = FakeRecognition;
  }, words);
}
