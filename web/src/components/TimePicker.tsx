import { Clock } from "lucide-react";
import { useEffect, useRef, useState, type KeyboardEvent, type RefObject } from "react";
import { PickerPopup } from "./PickerPopup";
import popup from "./PickerPopup.module.css";
import styles from "./TimePicker.module.css";

type Props = {
  // HH:MM in 24 hours, or "" for no time.
  value: string;
  onChange(value: string): void;
  id?: string;
  // Names the field when no <label> does.
  "aria-label"?: string;
  "aria-describedby"?: string;
  disabled?: boolean;
  // Offers a Clear button that sets "".
  clearable?: boolean;
  // Layout only (width, flex). The look is the component's own.
  className?: string;
};

const hours = Array.from({ length: 24 }, (_, hour) => String(hour).padStart(2, "0"));
const minutes = Array.from({ length: 60 }, (_, minute) => String(minute).padStart(2, "0"));

function split(value: string): [string, string] | null {
  const match = /^(\d{2}):(\d{2})/.exec(value);
  return match ? [match[1]!, match[2]!] : null;
}

// A time field with our own hour and minute lists, for the same reason as
// DatePicker: the browser's time picker ignores the app's fonts and colors.
export function TimePicker({
  value,
  onChange,
  id,
  "aria-label": ariaLabel,
  "aria-describedby": describedBy,
  disabled,
  clearable,
  className,
}: Props) {
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  // A <label> that wraps or points at the trigger titles the popup too.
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
  const title = ariaLabel ?? (labelText || "Time");

  const trigger = (
    <button
      ref={triggerRef}
      type="button"
      id={id}
      aria-label={ariaLabel}
      aria-describedby={describedBy}
      aria-haspopup="dialog"
      aria-expanded={open}
      disabled={disabled}
      data-value={value}
      className={[popup.trigger, className].filter(Boolean).join(" ")}
    >
      <span className={popup.value} data-placeholder={value === "" || undefined}>
        {value === "" ? "--:--" : value}
      </span>
      <Clock className={popup.icon} size={14} aria-hidden="true" />
    </button>
  );

  return (
    <PickerPopup
      open={open}
      onOpenChange={changeOpen}
      trigger={trigger}
      title={title}
      focusSelector="[data-column='hour'] [tabindex='0']"
    >
      <Columns
        value={value}
        clearable={clearable}
        onChange={onChange}
        onClose={() => setOpen(false)}
      />
    </PickerPopup>
  );
}

function Columns({
  value,
  clearable,
  onChange,
  onClose,
}: {
  value: string;
  clearable?: boolean;
  onChange(value: string): void;
  onClose(): void;
}) {
  const [hour, minute] = split(value) ?? ["00", "00"];
  const hourRef = useRef<HTMLDivElement>(null);
  const minuteRef = useRef<HTMLDivElement>(null);

  // Picking what is already there changes nothing, so the owner does not
  // save or sync the same value twice.
  function change(next: string) {
    if (next !== value) onChange(next);
  }

  function pickHour(next: string) {
    change(`${next}:${minute}`);
  }

  function pickMinute(next: string) {
    change(`${hour}:${next}`);
    onClose();
  }

  return (
    <div className={styles.picker}>
      <div className={styles.columns}>
        <Column
          kind="hour"
          label="Hour"
          items={hours}
          current={hour}
          selected={value !== ""}
          listRef={hourRef}
          onPick={pickHour}
          onSide={() => minuteRef.current?.querySelector<HTMLElement>("[tabindex='0']")?.focus()}
        />
        <Column
          kind="minute"
          label="Minute"
          items={minutes}
          current={minute}
          selected={value !== ""}
          listRef={minuteRef}
          onPick={pickMinute}
          onSide={() => hourRef.current?.querySelector<HTMLElement>("[tabindex='0']")?.focus()}
        />
      </div>
      <div className={popup.footer}>
        {clearable ? (
          <button
            type="button"
            className={popup.action}
            onClick={() => {
              if (value !== "") onChange("");
              onClose();
            }}
          >
            Clear
          </button>
        ) : (
          <span />
        )}
        <button type="button" className={popup.action} onClick={onClose}>
          Done
        </button>
      </div>
    </div>
  );
}

function Column({
  kind,
  label,
  items,
  current,
  selected,
  listRef,
  onPick,
  onSide,
}: {
  kind: "hour" | "minute";
  label: string;
  items: string[];
  current: string;
  // False while the field is empty: the lists start at 00 without marking it.
  selected: boolean;
  listRef: RefObject<HTMLDivElement | null>;
  onPick(value: string): void;
  onSide(): void;
}) {
  const [active, setActive] = useState(() => Math.max(items.indexOf(current), 0));
  // Follow a change made in the other column or by a click.
  const [seen, setSeen] = useState(current);
  if (seen !== current) {
    setSeen(current);
    setActive(Math.max(items.indexOf(current), 0));
  }

  const moved = useRef(false);
  useEffect(() => {
    const option = listRef.current?.querySelector<HTMLElement>("[tabindex='0']");
    // jsdom has no scrollIntoView.
    option?.scrollIntoView?.({ block: moved.current ? "nearest" : "center" });
    if (moved.current) option?.focus();
  }, [active, listRef]);

  function move(next: number) {
    moved.current = true;
    setActive(Math.min(Math.max(next, 0), items.length - 1));
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const { key } = event;
    if (key === "ArrowDown") move(active + 1);
    else if (key === "ArrowUp") move(active - 1);
    else if (key === "Home") move(0);
    else if (key === "End") move(items.length - 1);
    else if (key === "Enter" || key === " ") onPick(items[active]!);
    else if (key === "ArrowLeft" || key === "ArrowRight") onSide();
    else return;
    event.preventDefault();
    event.stopPropagation();
  }

  return (
    <div
      ref={listRef}
      role="listbox"
      aria-label={label}
      data-column={kind}
      className={styles.column}
      onKeyDown={onKeyDown}
    >
      {items.map((item, index) => (
        <div
          key={item}
          role="option"
          aria-label={kind === "minute" ? `:${item}` : item}
          aria-selected={selected && item === current}
          tabIndex={index === active ? 0 : -1}
          className={styles.option}
          onClick={() => onPick(item)}
        >
          {item}
        </div>
      ))}
    </div>
  );
}
