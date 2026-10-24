import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";

export type AutosaveStatus = "idle" | "edited" | "saving" | "saved" | "failed";

type Options<T> = {
  debounceMs?: number;
  enabled?: boolean;
  // What the server holds. A change to it while nothing is pending is not an
  // edit, so a background refresh that rewrites the field is never saved back.
  baseline?: T;
};

// Debounced save of a value that the caller keeps in its own state. The
// caller's copy is never touched here, so a failed save loses nothing.
export function useAutosave<T>(
  value: T,
  save: (value: T) => Promise<void>,
  opts: Options<T> = {},
): { status: AutosaveStatus; flush(): Promise<void>; retry(): void } {
  const { debounceMs = 800, enabled = true, baseline } = opts;
  const [status, setStatus] = useState<AutosaveStatus>("idle");
  const statusRef = useRef<AutosaveStatus>("idle");
  const valueRef = useRef(value);
  const saveRef = useRef(save);
  const savedRef = useRef(value);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const inflight = useRef<Promise<void> | null>(null);
  const enabledRef = useRef(enabled);

  useLayoutEffect(() => {
    valueRef.current = value;
    saveRef.current = save;
    enabledRef.current = enabled;
  });

  const update = useCallback((next: AutosaveStatus) => {
    statusRef.current = next;
    setStatus(next);
  }, []);

  const clearTimer = useCallback(() => {
    if (timer.current !== null) clearTimeout(timer.current);
    timer.current = null;
  }, []);

  // Saves whatever is current; a save already running is waited for first so
  // two requests never race and the older one cannot land last.
  const run = useCallback(async (): Promise<void> => {
    clearTimer();
    // A loop, not recursion: text typed during a request is the next save.
    for (;;) {
      if (inflight.current !== null) await inflight.current;
      if (Object.is(valueRef.current, savedRef.current)) return;
      const sending = valueRef.current;
      update("saving");
      const request = (async () => {
        try {
          await saveRef.current(sending);
          savedRef.current = sending;
          update(Object.is(valueRef.current, sending) ? "saved" : "edited");
        } catch {
          update("failed");
        }
      })();
      inflight.current = request;
      await request;
      inflight.current = null;
      // A pending debounce timer will send the newer text itself.
      if (statusRef.current !== "edited" || timer.current !== null) return;
    }
  }, [clearTimer, update]);

  const flush = useCallback(async () => {
    await run();
  }, [run]);

  const retry = useCallback(() => {
    void run();
  }, [run]);

  useEffect(() => {
    if (baseline !== undefined && (statusRef.current === "idle" || statusRef.current === "saved")) {
      savedRef.current = baseline;
    }
  }, [baseline]);

  useEffect(() => {
    if (!enabled || Object.is(value, savedRef.current)) return;
    if (statusRef.current !== "saving") update("edited");
    clearTimer();
    timer.current = setTimeout(() => {
      timer.current = null;
      void run();
    }, debounceMs);
    return clearTimer;
  }, [value, enabled, debounceMs, run, clearTimer, update]);

  useEffect(() => {
    const onBeforeUnload = () => {
      // No preventDefault: a prompt would nag on every reload, and the
      // request is best effort.
      void run();
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => {
      window.removeEventListener("beforeunload", onBeforeUnload);
      if (enabledRef.current) void run();
    };
  }, [run]);

  return { status, flush, retry };
}
