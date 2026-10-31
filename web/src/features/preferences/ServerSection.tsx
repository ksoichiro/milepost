import { useState, type SubmitEvent } from "react";
import { useUpdateSettings } from "../../api/mutations";
import { useRefineStatus, useSettings } from "../../api/queries";
import { AutoStartSection } from "./AutoStartSection";
import styles from "./PreferencesScreen.module.css";

const modelHint = "An alias such as sonnet or opus, or a model ID such as claude-sonnet-5-5.";

const watchHint =
  "After a pull request is recorded, fuda checks its status on GitHub every 30 seconds for this long. 0 turns watching off. Up to 240.";

// Its own mutation and form: the refine form's "Checking…" label belongs to
// the model probe, which saving only the watch time never runs.
function WatchField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  const stored = String(settings.data?.pr_watch_minutes ?? 30);
  const [draft, setDraft] = useState(stored);
  const [synced, setSynced] = useState(stored);
  if (stored !== synced && !update.isPending) {
    setSynced(stored);
    setDraft(stored);
  }

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    update.mutate({ pr_watch_minutes: Number(draft) });
  }

  return (
    // noValidate: the server owns the range and its message is what is shown.
    <form className={styles.section} onSubmit={submit} noValidate>
      <div className={styles.field}>
        <label htmlFor="pref-pr-watch">Pull request watch</label>
        <div>
          <input
            id="pref-pr-watch"
            className={styles.input}
            type="number"
            min={0}
            max={240}
            step={1}
            value={draft}
            onChange={(changed) => setDraft(changed.target.value)}
          />{" "}
          minutes
        </div>
        <span className={styles.hint}>{watchHint}</span>
        {update.error && (
          <span className={styles.error} role="alert">
            {update.error.message}
          </span>
        )}
      </div>
      <div>
        <button
          type="submit"
          className={styles.saveButton}
          aria-label="Save watch time"
          disabled={update.isPending || draft.trim() === ""}
        >
          Save
        </button>
      </div>
    </form>
  );
}

export function ServerSection() {
  const settings = useSettings();
  const refine = useRefineStatus();
  const update = useUpdateSettings();
  const stored = settings.data?.refine_model ?? "";
  const [draft, setDraft] = useState(stored);
  const saving = update.isPending;

  // The draft follows the server so a change made elsewhere shows up, but
  // never while a save is in flight or it would overwrite what was typed.
  // Adjusted during render, as React advises, instead of in an effect.
  const [synced, setSynced] = useState(stored);
  if (stored !== synced && !saving) {
    setSynced(stored);
    setDraft(stored);
  }

  const unavailable = refine.data?.available === false;
  const modelDefault = settings.data?.refine_model_default;
  const placeholder = modelDefault ? `${modelDefault} (default)` : "Claude Code default";

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    update.mutate({ refine_model: draft.trim() });
  }

  return (
    <>
      <form className={styles.section} onSubmit={submit}>
        <h2 className={styles.subheading}>Server</h2>
        <span className={styles.hint}>Stored on the server and shared by every device.</span>
        <div className={styles.field}>
          <label htmlFor="pref-refine-model">Refine model</label>
          <input
            id="pref-refine-model"
            className={styles.input}
            value={draft}
            placeholder={placeholder}
            disabled={unavailable}
            onChange={(changed) => setDraft(changed.target.value)}
          />
          <span className={styles.hint}>{unavailable ? refine.data?.reason : modelHint}</span>
          {update.error && (
            <span className={styles.error} role="alert">
              {update.error.message}
            </span>
          )}
        </div>
        <div>
          <button type="submit" className={styles.saveButton} disabled={unavailable || saving}>
            {saving ? "Checking…" : "Save"}
          </button>
        </div>
      </form>
      <WatchField />
      <AutoStartSection />
    </>
  );
}
