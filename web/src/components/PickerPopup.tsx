import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import type { ReactElement, ReactNode } from "react";
import { useViewport } from "../lib/useViewport";
import styles from "./PickerPopup.module.css";

type Props = {
  open: boolean;
  onOpenChange(open: boolean): void;
  // The button that opens the popup. Radix wires its aria and focus return.
  trigger: ReactElement;
  // Names the popup, and is the visible title of the phone sheet.
  title: string;
  // The element to focus on opening, inside the popup.
  focusSelector: string;
  children: ReactNode;
};

// The popup of the date and time pickers: a popover on a desktop and a bottom
// sheet on a phone, the way Select opens. The browser's own pickers cannot be
// styled beyond light and dark, so these replace them.
export function PickerPopup({
  open,
  onOpenChange,
  trigger,
  title,
  focusSelector,
  children,
}: Props) {
  const phone = useViewport() === "phone";
  const focusInside = (openEvent: Event) => {
    openEvent.preventDefault();
    (openEvent.currentTarget as HTMLElement).querySelector<HTMLElement>(focusSelector)?.focus();
  };

  if (phone) {
    return (
      <Dialog.Root open={open} onOpenChange={onOpenChange}>
        <Dialog.Trigger asChild>{trigger}</Dialog.Trigger>
        <Dialog.Portal>
          <Dialog.Overlay className={styles.overlay} />
          <Dialog.Content
            className={styles.sheet}
            data-sheet=""
            aria-describedby={undefined}
            onOpenAutoFocus={focusInside}
          >
            <Dialog.Title className={styles.sheetTitle}>{title}</Dialog.Title>
            {children}
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    );
  }

  return (
    <Popover.Root open={open} onOpenChange={onOpenChange}>
      <Popover.Trigger asChild>{trigger}</Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          className={styles.content}
          role="dialog"
          aria-label={title}
          align="start"
          sideOffset={4}
          collisionPadding={8}
          onOpenAutoFocus={focusInside}
        >
          {children}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
