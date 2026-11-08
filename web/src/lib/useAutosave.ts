import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { errorMessage } from "../api/mutations.tasks";
import { toast } from "../components/Toast";

export type AutosaveStatus = "idle" | "edited" | "saving" | "saved" | "failed";

type Options<T> = {
  debounceMs?: number;
  enabled?: boolean;
  // What the server holds. A change to it while nothing is pending is not an
  // edit, so a background refresh that rewrites the field is never saved back.
  baseline?: T;
  // True when the editor renders the "failed" status with its own retry.
  // Otherwise a failure while mounted raises a toast without Retry: a Retry
  // there would replay this text even after newer text was saved.
  showsFailure?: boolean;
};

// The editor is gone, so the toast holds the only copy of the text, and its
// Retry sends exactly that text.
function reportLost<T>(error: unknown, value: T, save: (value: T) => Promise<void>): void {
  toast.error(errorMessage(error), {
    retry: () => {
      save(value).catch((again: unknown) => reportLost(again, value, save));
    },
  });
}

// Debounced save of a value that the caller keeps in its own state. The
// caller's copy is never touched here, so a failed save loses nothing.
export function useAutosave<T>(
  value: T,
  save: (value: T) => Promise<void>,
  opts: Options<T> = {},
): { status: AutosaveStatus; flush(): Promise<boolean>; retry(): void } {
  const { debounceMs = 800, enabled = true, baseline, showsFailure = false } = opts;
  const [status, setStatus] = useState<AutosaveStatus>("idle");
  const statusRef = useRef<AutosaveStatus>("idle");
  const valueRef = useRef(value);
  const saveRef = useRef(save);
  const savedRef = useRef(value);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const inflight = useRef<Promise<void> | null>(null);
  const enabledRef = useRef(enabled);
  const showsFailureRef = useRef(showsFailure);
  const mounted = useRef(true);

  useLayoutEffect(() => {
    valueRef.current = value;
    saveRef.current = save;
    enabledRef.current = enabled;
    showsFailureRef.current = showsFailure;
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
        } catch (error) {
          update("failed");
          if (!mounted.current) reportLost(error, sending, saveRef.current);
          else if (!showsFailureRef.current) toast.error(errorMessage(error));
        }
      })();
      inflight.current = request;
      await request;
      inflight.current = null;
      // A pending debounce timer will send the newer text itself.
      if (statusRef.current !== "edited" || timer.current !== null) return;
    }
  }, [clearTimer, update]);

  // True when nothing is left unsaved afterwards, so a caller that must not
  // go on with unsaved text (see Apply) can tell a failed save.
  const flush = useCallback(async () => {
    await run();
    return Object.is(valueRef.current, savedRef.current);
  }, [run]);

  const retry = useCallback(() => {
    void run();
  }, [run]);

  // Layout effects, not passive ones: the status must turn to "edited" before
  // the browser paints the edit. Otherwise one frame shows the text changed
  // but the status still saved, and a click in that frame (Mark reviewed right
  // after Answer) lands on a button that is disabled a moment later.
  // The baseline effect stays first so a server-driven change is never seen as an edit.
  useLayoutEffect(() => {
    if (baseline !== undefined && (statusRef.current === "idle" || statusRef.current === "saved")) {
      savedRef.current = baseline;
    }
  }, [baseline]);

  useLayoutEffect(() => {
    if (Object.is(value, savedRef.current)) {
      // Edited back to what the server holds (Escape reverts a draft): nothing
      // is pending, so the field follows the server again.
      if (statusRef.current === "edited" && inflight.current === null) update("idle");
      return;
    }
    if (!enabled) return;
    if (statusRef.current !== "saving") update("edited");
    clearTimer();
    timer.current = setTimeout(() => {
      timer.current = null;
      void run();
    }, debounceMs);
    return clearTimer;
  }, [value, enabled, debounceMs, run, clearTimer, update]);

  useEffect(() => {
    mounted.current = true;
    const onBeforeUnload = () => {
      // No preventDefault: a prompt would nag on every reload, and the
      // request is best effort.
      void run();
    };
    window.addEventListener("beforeunload", onBeforeUnload);
    return () => {
      window.removeEventListener("beforeunload", onBeforeUnload);
      mounted.current = false;
      if (enabledRef.current) void run();
    };
  }, [run]);

  return { status, flush, retry };
}
