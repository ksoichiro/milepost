import * as Dialog from "@radix-ui/react-dialog";
import { useLayoutEffect, useRef, type ComponentProps } from "react";

// The elements that may take the focus back, the best one first.
type Openers = HTMLElement[];

// The dialogs on screen, the newest last.
const openDialogs: Openers[] = [];

// Dialog.Content for a dialog that is opened by state instead of a
// Dialog.Trigger. Radix hands focus back to the trigger only, and without one
// it leaves the focus on the body. This returns it to the element that had it
// when the dialog opened.
export function DialogContent(
  props: Omit<ComponentProps<typeof Dialog.Content>, "onCloseAutoFocus">,
) {
  const openers = useRef<Openers | null>(null);
  // Read while rendering: an autoFocus field inside takes the focus on commit,
  // before any effect or onOpenAutoFocus.
  if (openers.current === null) {
    const active = document.activeElement;
    openers.current = active instanceof HTMLElement && active !== document.body ? [active] : [];
  }

  useLayoutEffect(() => {
    const own = openers.current;
    if (own === null) return;
    openDialogs.push(own);
    return () => {
      openDialogs.splice(openDialogs.indexOf(own), 1);
    };
  }, []);

  return (
    <Dialog.Content
      {...props}
      onCloseAutoFocus={(event) => {
        event.preventDefault();
        const own = openers.current ?? [];
        const active = document.activeElement;
        if (active !== null && active !== document.body) {
          // Something took the focus on purpose. When that is a dialog this one
          // opened (the palette does so), it returns the focus in our place.
          openDialogs.at(-1)?.push(...own);
          return;
        }
        own.find((element) => element.isConnected)?.focus({ preventScroll: true });
      }}
    />
  );
}
