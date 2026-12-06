import { act } from "@testing-library/react";
import { afterEach, vi } from "vitest";

// A stand-in for the browser's SpeechRecognition that tests drive by hand.
export class FakeRecognition {
  static instances: FakeRecognition[] = [];
  lang = "";
  continuous = false;
  interimResults = false;
  onresult: ((event: unknown) => void) | null = null;
  onerror: ((event: { error: string }) => void) | null = null;
  onend: (() => void) | null = null;
  started = false;
  constructor() {
    FakeRecognition.instances.push(this);
  }
  start() {
    this.started = true;
  }
  stop() {
    this.started = false;
    this.onend?.();
  }
  abort() {
    this.started = false;
  }
  // Each part is one result; the event carries all results so far.
  say(...parts: string[]) {
    act(() => this.onresult?.({ results: parts.map((transcript) => [{ transcript }]) }));
  }
  fail(error: string) {
    act(() => this.onerror?.({ error }));
  }
}

export function installSpeech() {
  FakeRecognition.instances = [];
  vi.stubGlobal("SpeechRecognition", FakeRecognition);
  return FakeRecognition;
}

afterEach(() => {
  vi.unstubAllGlobals();
});
