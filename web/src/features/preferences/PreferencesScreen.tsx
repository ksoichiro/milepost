import { useEffect, useRef, useState } from "react";
import { appUrl } from "../../lib/base";
import { renderLaunchText } from "../../lib/launchText";
import { setPreferences, usePreferences, type Theme } from "../../lib/preferences";
import { disablePush, enablePush, getPushState, syncPush, type PushState } from "../../lib/push";
import styles from "./PreferencesScreen.module.css";
import { ServerSection } from "./ServerSection";

const themes: { value: Theme; label: string }[] = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

const sample = { display_id: "MOD-42", title: "Example task" };

const pushHints: Partial<Record<PushState, string>> = {
  unsupported: "Needs HTTPS or localhost and the installed service worker.",
  blocked: "Notifications are blocked for this site. Allow them in the browser to turn this on.",
};

export function PreferencesScreen() {
  const preferences = usePreferences();
  const [pushState, setPushState] = useState<PushState | null>(null);

  const [pushBusy, setPushBusy] = useState(false);
  const [pushError, setPushError] = useState<string | null>(null);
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

  return (
    <div className={styles.screen}>
      <h1 className={styles.heading}>Preferences</h1>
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
      <div className={styles.field}>
        <label htmlFor="pref-template">Launch template</label>
        <input
          id="pref-template"
          className={styles.input}
          value={preferences.launchTemplate}
          onChange={(changed) => setPreferences({ launchTemplate: changed.target.value })}
        />
        <span className={styles.hint}>
          Placeholders: {"{id}"}, {"{title}"}, {"{url}"}.
        </span>
        <output className={styles.preview} data-testid="launch-preview">
          {renderLaunchText(
            preferences.launchTemplate,
            sample,
            appUrl(`/p/MOD/tasks/${sample.display_id}`),
          )}
        </output>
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
            className={styles.button}
            onClick={() => setPreferences({ token: null })}
          >
            Forget token
          </button>
        </div>
      )}
      <ServerSection />
    </div>
  );
}
