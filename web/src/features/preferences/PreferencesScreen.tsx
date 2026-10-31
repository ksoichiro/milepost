import { useState } from "react";
import { appUrl } from "../../lib/base";
import { renderLaunchText } from "../../lib/launchText";
import {
  notificationSupport,
  requestNotificationPermission,
  type NotificationSupport,
} from "../../lib/notifications";
import { setPreferences, usePreferences, type Theme } from "../../lib/preferences";
import styles from "./PreferencesScreen.module.css";
import { ServerSection } from "./ServerSection";

const themes: { value: Theme; label: string }[] = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

const sample = { display_id: "MOD-42", title: "Example task" };

// Why a notification option cannot be turned on, shared by both options.
const blockedHints: Partial<Record<NotificationSupport, string>> = {
  default: "The browser asks for permission when you turn this on.",
  denied: "Notifications are blocked for this site. Allow them in the browser to turn this on.",
  unsupported: "Notifications are not available here. They need HTTPS or localhost.",
};

const notificationOptions = [
  {
    field: "refineNotifications",
    label: "Notify when a refine finishes",
    granted: "Shown for every refine that finishes while fuda is open in a tab.",
  },
  {
    field: "agentNotifications",
    label: "Notify when an agent needs you",
    granted:
      "Shown when an agent waits for an answer, ends its turn or fails, while fuda is open in a tab.",
  },
] as const;

export function PreferencesScreen() {
  const preferences = usePreferences();
  const [support, setSupport] = useState(notificationSupport);

  async function toggleNotifications(
    field: (typeof notificationOptions)[number]["field"],
    on: boolean,
  ) {
    if (!on) {
      setPreferences({ [field]: false });
      return;
    }
    const answer = await requestNotificationPermission();
    setSupport(answer);
    setPreferences({ [field]: answer === "granted" });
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
      {notificationOptions.map((option) => (
        <div key={option.field} className={styles.field}>
          <label className={styles.radio}>
            <input
              type="checkbox"
              checked={preferences[option.field] && support === "granted"}
              disabled={support === "denied" || support === "unsupported"}
              onChange={(changed) => void toggleNotifications(option.field, changed.target.checked)}
            />
            {option.label}
          </label>
          <span className={styles.hint}>
            {support === "granted" ? option.granted : blockedHints[support]}
          </span>
        </div>
      ))}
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
