import { useCallback, useEffect, useRef, useState } from "react";

// The parts of the Web Speech API that lib.dom does not declare.
type SpeechAlternative = { transcript: string };
type SpeechResult = { readonly length: number; [index: number]: SpeechAlternative };
type SpeechEvent = { results: { readonly length: number; [index: number]: SpeechResult } };
type SpeechErrorEvent = { error: string };
type Recognition = {
  lang: string;
  continuous: boolean;
  interimResults: boolean;
  onresult: ((event: SpeechEvent) => void) | null;
  onerror: ((event: SpeechErrorEvent) => void) | null;
  onend: (() => void) | null;
  start(): void;
  stop(): void;
  abort(): void;
};
type RecognitionConstructor = new () => Recognition;

function recognitionConstructor(): RecognitionConstructor | undefined {
  const scope = window as unknown as {
    SpeechRecognition?: RecognitionConstructor;
    webkitSpeechRecognition?: RecognitionConstructor;
  };
  // Chrome only has the prefixed name.
  return scope.SpeechRecognition ?? scope.webkitSpeechRecognition;
}

const errorMessages: Record<string, string> = {
  "not-allowed": "Microphone access was denied.",
  "service-not-allowed": "Microphone access was denied.",
  "audio-capture": "No microphone was found.",
  "no-speech": "No speech was heard.",
  network: "Could not reach the speech recognition service.",
};

// The dictated text goes after what was already typed, with a space between
// unless the text is empty or already ends in whitespace.
function append(base: string, spoken: string): string {
  if (spoken === "") return base;
  if (base === "" || /\s$/.test(base)) return base + spoken;
  return `${base} ${spoken}`;
}

export type SpeechInput = {
  supported: boolean;
  listening: boolean;
  error: string | null;
  toggle: () => void;
};

// Dictation into a text field through the browser's speech recognition. It only
// edits the text: sending stays with the owner. Typing or sending while it
// listens ends it, so the recognized words never overwrite what the owner did.
export function useSpeechInput(
  text: string,
  setText: (text: string) => void,
  disabled = false,
): SpeechInput {
  const supported = recognitionConstructor() !== undefined;
  const [listening, setListening] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const active = useRef<Recognition | null>(null);
  // What this hook last wrote: a different text means the owner changed it.
  const written = useRef<string | null>(null);
  const textRef = useRef(text);
  const setTextRef = useRef(setText);
  useEffect(() => {
    textRef.current = text;
    setTextRef.current = setText;
  });

  const abort = useCallback(() => {
    const recognition = active.current;
    active.current = null;
    if (recognition === null) return;
    recognition.onresult = null;
    recognition.onerror = null;
    recognition.onend = null;
    recognition.abort();
    setListening(false);
  }, []);

  const toggle = useCallback(() => {
    if (active.current !== null) {
      // stop() still delivers the last words before onend.
      active.current.stop();
      return;
    }
    const Constructor = recognitionConstructor();
    if (Constructor === undefined) return;
    const recognition = new Constructor();
    const base = textRef.current;
    recognition.lang = navigator.language;
    recognition.continuous = true;
    recognition.interimResults = true;
    recognition.onresult = (event) => {
      if (active.current !== recognition) return;
      let spoken = "";
      for (let i = 0; i < event.results.length; i++) spoken += event.results[i]![0]!.transcript;
      const next = append(base, spoken);
      written.current = next;
      setTextRef.current(next);
    };
    recognition.onerror = (event) => {
      // "aborted" is our own stop.
      if (event.error === "aborted") return;
      setError(errorMessages[event.error] ?? `Speech recognition failed (${event.error}).`);
    };
    recognition.onend = () => {
      if (active.current === recognition) active.current = null;
      setListening(false);
    };
    written.current = base;
    active.current = recognition;
    setError(null);
    setListening(true);
    try {
      recognition.start();
    } catch {
      active.current = null;
      setListening(false);
      setError("Could not start speech recognition.");
    }
  }, []);

  // Typing, sending or switching sessions ends the dictation.
  useEffect(() => {
    if (active.current !== null && text !== written.current) abort();
  }, [text, abort]);
  useEffect(() => {
    if (disabled) abort();
  }, [disabled, abort]);
  useEffect(() => abort, [abort]);

  return { supported, listening, error, toggle };
}
