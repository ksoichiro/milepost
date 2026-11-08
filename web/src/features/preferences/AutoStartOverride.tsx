import { useState } from "react";
import { useClearAutoStartOverride, useSetAutoStartOverride } from "../../api/mutations";
import type { components } from "../../api/schema";
import { getPreferences } from "../../lib/preferences";
import { MAX_OVERRIDE_HOURS, hoursLabel, parseHours } from "./overrideHours";
import styles from "./PreferencesScreen.module.css";

type Schemas = components["schemas"];
type Override = Schemas["AutoStartOverride"];

type HoursInputProps = {
  id: string;
  value: string;
  onChange(value: string): void;
};

export function HoursInput({ id, value, onChange }: HoursInputProps) {
  return (
    <input
      id={id}
      className={styles.input}
      type="number"
      inputMode="numeric"
      min={1}
      max={MAX_OVERRIDE_HOURS}
      step={1}
      value={value}
      onChange={(changed) => onChange(changed.target.value)}
      // The section is a form whose Enter saves the settings; this input is
      // not one of its fields.
      onKeyDown={(event) => {
        if (event.key === "Enter") event.preventDefault();
      }}
    />
  );
}

// Forces auto start on or off for some hours whatever the windows say. It acts
// at once and is not part of the form's Save: the server keeps it apart from
// the settings.
export function OverrideControls({ override }: { override: Override | null | undefined }) {
  const [text, setText] = useState(() => String(getPreferences().autoStartOverrideHours));
  const set = useSetAutoStartOverride();
  const clear = useClearAutoStartOverride();
  const hours = parseHours(text);
  const busy = set.isPending || clear.isPending;
  const error = set.error ?? clear.error;

  function force(mode: "on" | "off") {
    if (hours === null) return;
    clear.reset();
    set.mutate({ mode, hours });
  }

  return (
    <div className={styles.field}>
      <label htmlFor="pref-auto-override-hours">Manual on or off for (hours, up to 24)</label>
      <HoursInput id="pref-auto-override-hours" value={text} onChange={setText} />
      <div>
        <button
          type="button"
          className={styles.button}
          disabled={hours === null || busy}
          onClick={() => force("on")}
        >
          {`Turn on for ${hours === null ? "N hours" : hoursLabel(hours)}`}
        </button>{" "}
        <button
          type="button"
          className={styles.button}
          disabled={hours === null || busy}
          onClick={() => force("off")}
        >
          {`Turn off for ${hours === null ? "N hours" : hoursLabel(hours)}`}
        </button>
        {override != null && (
          <>
            {" "}
            <button
              type="button"
              className={styles.button}
              disabled={busy}
              onClick={() => {
                set.reset();
                clear.mutate();
              }}
            >
              Clear manual setting
            </button>
          </>
        )}
      </div>
      {error && (
        <span className={styles.error} role="alert">
          {error.message}
        </span>
      )}
    </div>
  );
}
