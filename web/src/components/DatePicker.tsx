import { CalendarDays, ChevronLeft, ChevronRight } from "lucide-react";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { PickerPopup } from "./PickerPopup";
import popup from "./PickerPopup.module.css";
import styles from "./DatePicker.module.css";

type Props = {
  // YYYY-MM-DD, or "" for no date.
  value: string;
  onChange(value: string): void;
  "aria-label": string;
  id?: string;
  disabled?: boolean;
  // Offers a Clear button that sets "".
  clearable?: boolean;
  // Shown while there is no date.
  placeholder?: string;
  // The day the calendar starts on while there is no date. Today by default.
  openTo?: string;
  // Borderless until hovered, for a field inside a row.
  quiet?: boolean;
  // Layout only (width, flex). The look is the component's own.
  className?: string;
};

type Day = { year: number; month: number; day: number };

const weekdays = ["Su", "Mo", "Tu", "We", "Th", "Fr", "Sa"];

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

function formatDay({ year, month, day }: Day): string {
  return `${year}-${pad(month + 1)}-${pad(day)}`;
}

function parseDay(value: string): Day | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
  if (!match) return null;
  return { year: Number(match[1]), month: Number(match[2]) - 1, day: Number(match[3]) };
}

function today(): Day {
  const now = new Date();
  return { year: now.getFullYear(), month: now.getMonth(), day: now.getDate() };
}

// Date normalizes overflow, so day 0 or 32 lands in the neighboring month.
function shift({ year, month, day }: Day, days: number, months = 0): Day {
  if (months !== 0) {
    // Jan 31 plus a month is the last day of February, not March 3.
    const last = new Date(year, month + months + 1, 0).getDate();
    const date = new Date(year, month + months, Math.min(day, last));
    return { year: date.getFullYear(), month: date.getMonth(), day: date.getDate() };
  }
  const date = new Date(year, month, day + days);
  return { year: date.getFullYear(), month: date.getMonth(), day: date.getDate() };
}

function sameDay(a: Day | null, b: Day): boolean {
  return a !== null && a.year === b.year && a.month === b.month && a.day === b.day;
}

// The six weeks shown for a month, starting on the Sunday on or before the 1st.
function weeksOf(year: number, month: number): Day[][] {
  const first = new Date(year, month, 1);
  const start: Day = { year, month, day: 1 - first.getDay() };
  const weeks: Day[][] = [];
  for (let week = 0; week < 6; week++) {
    weeks.push(Array.from({ length: 7 }, (_, weekday) => shift(start, week * 7 + weekday)));
  }
  return weeks;
}

function fullName({ year, month, day }: Day): string {
  return new Date(year, month, day).toLocaleDateString("en-US", {
    weekday: "long",
    month: "long",
    day: "numeric",
    year: "numeric",
  });
}

// A date field with our own calendar, so it follows the app's fonts and
// colors. The browser's date picker can only be switched between light and
// dark, and on a phone it opens a system dialog that looks like neither.
export function DatePicker({
  value,
  onChange,
  "aria-label": ariaLabel,
  id,
  disabled,
  clearable,
  placeholder = "No date",
  openTo,
  quiet,
  className,
}: Props) {
  const [open, setOpen] = useState(false);

  function pick(next: string) {
    setOpen(false);
    if (next !== value) onChange(next);
  }

  const trigger = (
    <button
      type="button"
      id={id}
      aria-label={ariaLabel}
      aria-haspopup="dialog"
      aria-expanded={open}
      disabled={disabled}
      data-value={value}
      data-quiet={quiet || undefined}
      className={[popup.trigger, className].filter(Boolean).join(" ")}
    >
      <span className={popup.value} data-placeholder={value === "" || undefined}>
        {value === "" ? placeholder : value}
      </span>
      <CalendarDays className={popup.icon} size={14} aria-hidden="true" />
    </button>
  );

  return (
    <PickerPopup
      open={open}
      onOpenChange={setOpen}
      trigger={trigger}
      title={ariaLabel}
      focusSelector="[data-focus-day]"
    >
      <Calendar value={value} openTo={openTo} clearable={clearable} onPick={pick} />
    </PickerPopup>
  );
}

// Mounted only while the popup is open, so each opening starts on the value.
function Calendar({
  value,
  openTo,
  clearable,
  onPick,
}: {
  value: string;
  openTo?: string;
  clearable?: boolean;
  onPick(value: string): void;
}) {
  const selected = parseDay(value);
  const [focus, setFocus] = useState<Day>(() => selected ?? parseDay(openTo ?? "") ?? today());
  const gridRef = useRef<HTMLDivElement>(null);
  // Focus follows the keyboard, but not the first render: the popup focuses
  // the day itself once it is in place.
  const moved = useRef(false);
  useEffect(() => {
    if (!moved.current) return;
    gridRef.current?.querySelector<HTMLElement>("[data-focus-day]")?.focus();
  }, [focus]);

  function move(next: Day) {
    moved.current = true;
    setFocus(next);
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;
    const weekday = new Date(focus.year, focus.month, focus.day).getDay();
    const moves: Record<string, () => Day> = {
      ArrowLeft: () => shift(focus, -1),
      ArrowRight: () => shift(focus, 1),
      ArrowUp: () => shift(focus, -7),
      ArrowDown: () => shift(focus, 7),
      Home: () => shift(focus, -weekday),
      End: () => shift(focus, 6 - weekday),
      PageUp: () => shift(focus, 0, event.shiftKey ? -12 : -1),
      PageDown: () => shift(focus, 0, event.shiftKey ? 12 : 1),
    };
    const next = moves[event.key];
    if (!next) return;
    event.preventDefault();
    move(next());
  }

  const now = today();
  const heading = new Date(focus.year, focus.month, 1).toLocaleDateString("en-US", {
    month: "long",
    year: "numeric",
  });

  return (
    <div className={styles.calendar}>
      <div className={styles.header}>
        <button
          type="button"
          className={styles.nav}
          aria-label="Previous month"
          onClick={() => setFocus(shift(focus, 0, -1))}
        >
          <ChevronLeft size={16} aria-hidden="true" />
        </button>
        <span className={styles.month} aria-live="polite">
          {heading}
        </span>
        <button
          type="button"
          className={styles.nav}
          aria-label="Next month"
          onClick={() => setFocus(shift(focus, 0, 1))}
        >
          <ChevronRight size={16} aria-hidden="true" />
        </button>
      </div>
      <div
        ref={gridRef}
        role="grid"
        aria-label={heading}
        className={styles.grid}
        onKeyDown={onKeyDown}
      >
        <div role="row" className={styles.week}>
          {weekdays.map((name, index) => (
            <span
              key={name}
              role="columnheader"
              className={styles.weekday}
              data-weekend={index === 0 || index === 6 || undefined}
            >
              {name}
            </span>
          ))}
        </div>
        {weeksOf(focus.year, focus.month).map((week) => (
          <div key={formatDay(week[0]!)} role="row" className={styles.week}>
            {week.map((day) => {
              const focused = sameDay(focus, day);
              return (
                <span key={formatDay(day)} role="gridcell">
                  <button
                    type="button"
                    tabIndex={focused ? 0 : -1}
                    aria-label={fullName(day)}
                    aria-pressed={sameDay(selected, day)}
                    aria-current={sameDay(now, day) ? "date" : undefined}
                    data-focus-day={focused || undefined}
                    data-outside={day.month !== focus.month || undefined}
                    className={styles.day}
                    onClick={() => onPick(formatDay(day))}
                  >
                    {day.day}
                  </button>
                </span>
              );
            })}
          </div>
        ))}
      </div>
      <div className={popup.footer}>
        {clearable ? (
          <button type="button" className={popup.action} onClick={() => onPick("")}>
            Clear
          </button>
        ) : (
          <span />
        )}
        <button type="button" className={popup.action} onClick={() => onPick(formatDay(now))}>
          Today
        </button>
      </div>
    </div>
  );
}
