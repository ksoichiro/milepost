import { useRouter } from "@tanstack/react-router";
import { ArrowLeft, ArrowRight } from "lucide-react";
import { useSyncExternalStore } from "react";

// The Navigation API is Chromium only and not in the TypeScript DOM lib yet.
type NavigationLike = EventTarget & { canGoBack: boolean; canGoForward: boolean };

function getNavigation(): NavigationLike | undefined {
  return (window as unknown as { navigation?: NavigationLike }).navigation;
}

function subscribe(onChange: () => void): () => void {
  const navigation = getNavigation();
  if (navigation === undefined) return () => {};
  navigation.addEventListener("currententrychange", onChange);
  return () => navigation.removeEventListener("currententrychange", onChange);
}

// A string snapshot keeps the equality check of useSyncExternalStore trivial.
// Where the Navigation API is missing the history cannot be inspected, so both
// buttons stay enabled rather than guess.
function getSnapshot(): string {
  const navigation = getNavigation();
  if (navigation === undefined) return "both";
  return `${navigation.canGoBack ? "b" : ""}${navigation.canGoForward ? "f" : ""}`;
}

// Browser history back and forward as on-screen buttons: the installed PWA has
// no browser toolbar, and a phone has no keyboard shortcut.
export function HistoryNav({
  className,
  buttonClassName,
}: {
  className?: string;
  buttonClassName?: string;
}) {
  const router = useRouter();
  const state = useSyncExternalStore(subscribe, getSnapshot, () => "both");
  const canBack = state === "both" || state.includes("b");
  const canForward = state === "both" || state.includes("f");
  return (
    <div className={className} role="group" aria-label="History">
      <button
        type="button"
        className={buttonClassName}
        aria-label="Go back"
        title="Go back"
        disabled={!canBack}
        onClick={() => router.history.back()}
      >
        <ArrowLeft size={16} aria-hidden />
      </button>
      <button
        type="button"
        className={buttonClassName}
        aria-label="Go forward"
        title="Go forward"
        disabled={!canForward}
        onClick={() => router.history.forward()}
      >
        <ArrowRight size={16} aria-hidden />
      </button>
    </div>
  );
}
