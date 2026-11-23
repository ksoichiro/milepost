import * as Dialog from "@radix-ui/react-dialog";
import * as Popover from "@radix-ui/react-popover";
import { useId, useRef, useState, type KeyboardEvent } from "react";
import { useViewport } from "../lib/useViewport";
import { Listbox, type ListboxItem } from "./Listbox";
import styles from "./Select.module.css";

export type SelectOption = {
  value: string;
  label: string;
  // A line under the label that tells what the choice does.
  description?: string;
  disabled?: boolean;
};

type Props = {
  value: string;
  options: SelectOption[];
  onChange(value: string): void;
  disabled?: boolean;
  id?: string;
  // Names the control when no <label> does, and titles the phone sheet.
  "aria-label"?: string;
  // Titles the phone sheet when there is no aria-label.
  title?: string;
  // Shown while the value matches no option.
  placeholder?: string;
  // Layout only (width, flex). The look is the component's own.
  className?: string;
  // A smaller control for toolbars.
  compact?: boolean;
};

// A drop-in for the browser's <select>: the same value/onChange contract, but
// the list is ours so it looks and works the same everywhere. It opens as a
// popover on a desktop and as a bottom sheet on a phone, like the task chips.
export function Select({
  value,
  options,
  onChange,
  disabled,
  id,
  "aria-label": ariaLabel,
  title,
  placeholder,
  className,
  compact,
}: Props) {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  // A <label> that wraps or points at the trigger names the list too, so the
  // phone sheet is titled "Merge method" and not a generic "Select".
  const [labelText, setLabelText] = useState("");
  function changeOpen(next: boolean) {
    if (next) {
      const label = triggerRef.current?.labels?.[0];
      const own = Array.from(label?.childNodes ?? [])
        .filter((node) => node.nodeType === Node.TEXT_NODE)
        .map((node) => node.textContent ?? "")
        .join(" ");
      setLabelText(own.replace(/\s+/g, " ").trim());
    }
    setOpen(next);
  }
  const phone = useViewport() === "phone";
  const prefix = useId();
  const selected = options.find((option) => option.value === value);
  const name = ariaLabel ?? title ?? (labelText || "Select");

  const items: ListboxItem[] = options.map((option) => ({
    value: option.value,
    label: option.label,
    description: option.description,
    disabled: option.disabled,
  }));

  const trigger = (
    <button
      ref={triggerRef}
      type="button"
      role="combobox"
      id={id}
      aria-label={ariaLabel}
      aria-haspopup="listbox"
      aria-expanded={open}
      disabled={disabled}
      data-value={value}
      data-compact={compact || undefined}
      className={[styles.trigger, className].filter(Boolean).join(" ")}
      onKeyDown={(keyEvent: KeyboardEvent<HTMLButtonElement>) => {
        if (keyEvent.key === "ArrowDown" || keyEvent.key === "ArrowUp") {
          keyEvent.preventDefault();
          changeOpen(true);
        }
      }}
    >
      <span className={styles.value} data-placeholder={selected === undefined || undefined}>
        {selected?.label ?? placeholder ?? ""}
      </span>
      <span className={styles.chevron} aria-hidden="true">
        ▾
      </span>
    </button>
  );

  function pick(next: string | null) {
    if (next !== null) onChange(next);
    setOpen(false);
  }

  const list = (
    <Listbox items={items} current={value} idPrefix={prefix} label={name} onPick={pick} />
  );

  // Focus goes to the list on opening, and Radix hands it back to the trigger
  // on closing.
  const focusList = (openEvent: Event) => {
    openEvent.preventDefault();
    (openEvent.currentTarget as HTMLElement).querySelector<HTMLElement>("[role=listbox]")?.focus();
  };

  if (phone) {
    return (
      <Dialog.Root open={open} onOpenChange={changeOpen}>
        <Dialog.Trigger asChild>{trigger}</Dialog.Trigger>
        <Dialog.Portal>
          <Dialog.Overlay className={styles.overlay} />
          <Dialog.Content
            className={styles.sheet}
            data-sheet=""
            aria-describedby={undefined}
            onOpenAutoFocus={focusList}
          >
            <Dialog.Title className={styles.sheetTitle}>{name}</Dialog.Title>
            {list}
          </Dialog.Content>
        </Dialog.Portal>
      </Dialog.Root>
    );
  }

  return (
    <Popover.Root open={open} onOpenChange={changeOpen}>
      <Popover.Trigger asChild>{trigger}</Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          className={styles.content}
          align="start"
          sideOffset={4}
          collisionPadding={8}
          onOpenAutoFocus={focusList}
        >
          {list}
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
