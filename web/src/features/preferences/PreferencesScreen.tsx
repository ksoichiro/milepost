import { useNavigate } from "@tanstack/react-router";
import { useEffect, useRef, useState } from "react";
import { retryFontStylesheet, webFontUrl } from "../../lib/fonts";
import { useFontStatus, type FontSlot } from "../../lib/fontStatus";
import { importedPaletteLabel } from "../../lib/base16";
import { paletteIds, paletteLabel } from "../../lib/palettes";
import {
  defaultFontSize,
  fontSizeRange,
  setPreferences,
  usePreferences,
  type Preferences,
  type Theme,
} from "../../lib/preferences";
import { disablePush, enablePush, getPushState, syncPush, type PushState } from "../../lib/push";
import { BinariesSection } from "./BinariesSection";
import { LeaveGuard } from "./LeaveGuard";
import { PaletteImport } from "./PaletteImport";
import styles from "./PreferencesScreen.module.css";
import { ServerSection } from "./ServerSection";
import { UpdaterSection } from "./UpdaterSection";
import { WorkKindsSection } from "./WorkKindsSection";

const themes: { value: Theme; label: string }[] = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

const pushHints: Partial<Record<PushState, string>> = {
  unsupported: "Needs HTTPS or localhost and the installed service worker.",
  blocked: "Notifications are blocked for this site. Allow them in the browser to turn this on.",
};

const bundledOptions = paletteIds.map((id) => (
  <option key={id} value={id}>
    {paletteLabel(id)}
  </option>
));

function FontUrlError({ slot, value }: { slot: FontSlot; value: string }) {
  const status = useFontStatus(slot);
  if (value.trim() !== "" && webFontUrl(value) === null) {
    return <span className={styles.error}>Enter an https:// URL</span>;
  }
  if (status === "error") {
    return (
      <span className={styles.error}>
        Could not load this stylesheet. The system font is used.{" "}
        <button
          type="button"
          className={styles.button}
          onClick={() => retryFontStylesheet(slot, value)}
        >
          Retry
        </button>
      </span>
    );
  }
  return null;
}

export function PreferencesScreen() {
  const preferences = usePreferences();
  const navigate = useNavigate();
  const [pushState, setPushState] = useState<PushState | null>(null);

  const [pushBusy, setPushBusy] = useState(false);
  const [pushError, setPushError] = useState<string | null>(null);
  // Kept as typed so "1" on the way to "16" is not rejected for being too small.
  const [sizeDraft, setSizeDraft] = useState<string | null>(null);
  // Syncs run one after another so an older window cannot land after a newer one.
  const syncChain = useRef<Promise<void>>(Promise.resolve());

  useEffect(() => {
    let current = true;
    void getPushState()
      .catch((): PushState => "unsupported")
      .then((state) => {
        if (current) setPushState(state);
      });
    return () => {
      current = false;
    };
  }, []);

  const quiet = { start: preferences.pushQuietStart, end: preferences.pushQuietEnd };

  async function togglePush(on: boolean) {
    setPushBusy(true);
    setPushError(null);
    try {
      if (on) {
        setPushState(await enablePush(quiet));
      } else {
        await disablePush();
        setPushState(await getPushState());
      }
    } catch (error) {
      setPushError(
        error instanceof Error && error.message !== ""
          ? error.message
          : "Could not change the notification setting.",
      );
    } finally {
      setPushBusy(false);
    }
  }

  // An empty time means "no window", so clearing either one clears both
  // instead of leaving a half-set window the server would have to reject.
  function changeQuiet(field: "start" | "end", value: string) {
    const next = value === "" ? { start: "", end: "" } : { ...quiet, [field]: value };
    setPreferences({ pushQuietStart: next.start, pushQuietEnd: next.end });
    // A half-set window is stored for the form but never sent to the server.
    if (pushState === "on" && (next.start === "") === (next.end === "")) {
      syncChain.current = syncChain.current.then(() => syncPush(next));
    }
  }

  function changeSize(value: string) {
    setSizeDraft(value);
    const size = Number(value);
    if (
      value !== "" &&
      Number.isInteger(size) &&
      size >= fontSizeRange.min &&
      size <= fontSizeRange.max
    ) {
      setPreferences({ fontSize: size });
    }
  }

  return (
    <div className={styles.screen}>
      <h1 className={styles.heading}>Preferences</h1>
      <section className={styles.group} aria-labelledby="pref-help-heading">
        <h2 id="pref-help-heading" className={styles.groupHeading}>
          Help
        </h2>
        <span className={styles.hint}>
          Ask how to configure and use fuda itself. The answers come from the documentation in this
          version of fuda.
        </span>
        <div>
          <button
            type="button"
            className={styles.button}
            onClick={() => void navigate({ to: "/help", search: { new: true } })}
          >
            Ask about fuda
          </button>
        </div>
      </section>
      <section className={styles.group} aria-labelledby="pref-browser-heading">
        <h2 id="pref-browser-heading" className={styles.groupHeading}>
          This browser
        </h2>
        <span className={styles.hint}>
          Kept in this browser only. Other devices keep their own.
        </span>
        <div className={styles.field}>
          <label htmlFor="pref-actor">Actor name</label>
          <input
            id="pref-actor"
            className={styles.input}
            value={preferences.actor}
            onChange={(changed) => setPreferences({ actor: changed.target.value })}
          />
          <span className={styles.hint}>Recorded as the author of your changes.</span>
        </div>
        <fieldset className={styles.fieldset}>
          <legend>Theme</legend>
          {themes.map((theme) => (
            <label key={theme.value} className={styles.radio}>
              <input
                type="radio"
                name="theme"
                checked={preferences.theme === theme.value}
                onChange={() => setPreferences({ theme: theme.value })}
              />
              {theme.label}
            </label>
          ))}
        </fieldset>
        <div className={styles.field}>
          <label htmlFor="pref-palette">Palette</label>
          <select
            id="pref-palette"
            className={styles.input}
            value={preferences.palette}
            onChange={(changed) =>
              setPreferences({ palette: changed.target.value as Preferences["palette"] })
            }
          >
            {preferences.importedPalettes.length === 0 ? (
              bundledOptions
            ) : (
              <>
                <optgroup label="Bundled">{bundledOptions}</optgroup>
                <optgroup label="Imported">
                  {preferences.importedPalettes.map((entry) => (
                    <option key={entry.id} value={entry.id}>
                      {importedPaletteLabel(entry)}
                    </option>
                  ))}
                </optgroup>
              </>
            )}
          </select>
          <span className={styles.hint}>
            Colors for the theme above. A palette without a variant for the current theme shows the
            default colors.
          </span>
        </div>
        <PaletteImport />
        <fieldset className={styles.fieldset}>
          <legend>Phone bar position</legend>
          {[
            { value: false, label: "Top" },
            { value: true, label: "Bottom" },
          ].map((option) => (
            <label key={option.label} className={styles.radio}>
              <input
                type="radio"
                name="topbar-position"
                checked={preferences.topbarBottom === option.value}
                onChange={() => setPreferences({ topbarBottom: option.value })}
              />
              {option.label}
            </label>
          ))}
          <span className={styles.hint}>
            Where the bar with the project menu sits on a phone. Wider screens ignore it.
          </span>
        </fieldset>
        <fieldset className={styles.fieldset}>
          <legend>Fonts</legend>
          <label htmlFor="pref-font-sans">Text font</label>
          <input
            id="pref-font-sans"
            className={styles.input}
            placeholder="System font"
            value={preferences.fontSans}
            onChange={(changed) => setPreferences({ fontSans: changed.target.value })}
          />
          <label htmlFor="pref-font-sans-url">Text font stylesheet URL</label>
          <input
            id="pref-font-sans-url"
            className={styles.input}
            placeholder="https://fonts.googleapis.com/css2?family=..."
            value={preferences.fontSansUrl}
            onChange={(changed) => setPreferences({ fontSansUrl: changed.target.value })}
          />
          <FontUrlError slot="sans" value={preferences.fontSansUrl} />
          <label htmlFor="pref-font-mono">Monospace font</label>
          <input
            id="pref-font-mono"
            className={styles.input}
            placeholder="System monospace font"
            value={preferences.fontMono}
            onChange={(changed) => setPreferences({ fontMono: changed.target.value })}
          />
          <label htmlFor="pref-font-mono-url">Monospace font stylesheet URL</label>
          <input
            id="pref-font-mono-url"
            className={styles.input}
            placeholder="https://fonts.googleapis.com/css2?family=..."
            value={preferences.fontMonoUrl}
            onChange={(changed) => setPreferences({ fontMonoUrl: changed.target.value })}
          />
          <FontUrlError slot="mono" value={preferences.fontMonoUrl} />
          <span className={styles.hint}>
            Font family names separated by commas. The system fonts are used when a name is not
            installed.
          </span>
          <span className={styles.hint}>
            Optional. Paste the stylesheet URL from the Google Fonts embed code (add display=swap),
            then write the family name in the field above.
          </span>
          <label htmlFor="pref-font-size">Base font size (px)</label>
          <input
            id="pref-font-size"
            className={styles.input}
            type="number"
            min={fontSizeRange.min}
            max={fontSizeRange.max}
            value={sizeDraft ?? String(preferences.fontSize)}
            onChange={(changed) => changeSize(changed.target.value)}
            onBlur={() => setSizeDraft(null)}
          />
          <span className={styles.hint}>
            {fontSizeRange.min} to {fontSizeRange.max}, {defaultFontSize} by default.
          </span>
        </fieldset>
        <div className={styles.field}>
          <label className={styles.radio}>
            <input
              type="checkbox"
              checked={pushState === "on"}
              disabled={
                pushBusy ||
                pushState === null ||
                pushState === "unsupported" ||
                pushState === "blocked"
              }
              onChange={(changed) => void togglePush(changed.target.checked)}
            />
            Notify when an agent needs you or a refine finishes
          </label>
          {pushState !== null && pushHints[pushState] !== undefined && (
            <span className={styles.hint}>{pushHints[pushState]}</span>
          )}
          {pushError !== null && (
            <span className={styles.hint} role="alert">
              {pushError}
            </span>
          )}
          <div>
            <label htmlFor="pref-quiet-start">Quiet hours from</label>{" "}
            <input
              id="pref-quiet-start"
              type="time"
              aria-describedby="pref-quiet-note"
              value={preferences.pushQuietStart}
              onChange={(changed) => changeQuiet("start", changed.target.value)}
            />{" "}
            <label htmlFor="pref-quiet-end">to</label>{" "}
            <input
              id="pref-quiet-end"
              type="time"
              aria-label="Quiet hours to"
              aria-describedby="pref-quiet-note"
              value={preferences.pushQuietEnd}
              onChange={(changed) => changeQuiet("end", changed.target.value)}
            />
          </div>
          <span id="pref-quiet-note" className={styles.hint}>
            Notifications arrive without sound in this window. Uses this browser's time zone.
          </span>
        </div>
        {preferences.token !== null && (
          <div>
            <button
              type="button"
              className={`${styles.button} ${styles.danger}`}
              onClick={() => setPreferences({ token: null })}
            >
              Forget token
            </button>
          </div>
        )}
      </section>
      <ServerSection />
      <WorkKindsSection />
      <BinariesSection />
      <UpdaterSection />
      <LeaveGuard />
    </div>
  );
}
