import {
  createContext,
  createElement,
  useContext,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { createShortcutRegistry, type Binding, type ShortcutRegistry } from "./shortcuts";

const ShortcutContext = createContext<ShortcutRegistry | null>(null);

export function ShortcutProvider({ children }: { children: ReactNode }) {
  const [registry] = useState(() => createShortcutRegistry());

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => registry.handle(event);
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [registry]);

  return createElement(ShortcutContext.Provider, { value: registry }, children);
}

// The scope is pushed once, on mount, and reads the latest bindings through a
// ref. Re-pushing whenever the bindings change (they close over the
// selection, so on nearly every key) would lift this scope above scopes
// pushed after it, such as an open popover.
export function useShortcuts(bindings: Binding[]): void {
  const registry = useContext(ShortcutContext);
  const latest = useRef(bindings);

  useLayoutEffect(() => {
    latest.current = bindings;
  });

  useEffect(() => registry?.push(() => latest.current), [registry]);
}
