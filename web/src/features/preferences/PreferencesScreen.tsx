import { appUrl } from "../../lib/base";
import { renderLaunchText } from "../../lib/launchText";
import { setPreferences, usePreferences, type Theme } from "../../lib/preferences";
import styles from "./PreferencesScreen.module.css";
import { ServerSection } from "./ServerSection";

const themes: { value: Theme; label: string }[] = [
  { value: "system", label: "System" },
  { value: "light", label: "Light" },
  { value: "dark", label: "Dark" },
];

const sample = { display_id: "MOD-42", title: "Example task" };

export function PreferencesScreen() {
  const preferences = usePreferences();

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
