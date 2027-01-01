import { Fragment, useState, type SubmitEvent } from "react";
import { errorMessage, useUpdateSettings } from "../../api/mutations";
import { useRefineStatus, useSettings } from "../../api/queries";
import { AutosaveInput } from "../../components/AutosaveInput";
import { Select } from "../../components/Select";
import { renderSampleLaunchText } from "../../lib/launchText";
import { AutoStartSection } from "./AutoStartSection";
import { SaveButton } from "./SaveButton";
import { BACKENDS, BACKEND_CHOICES, backendLabel, type Backend } from "../agent/choices";
import styles from "./PreferencesScreen.module.css";

const modelHint =
  "Claude Code only. An alias such as sonnet or opus, or a model ID such as claude-sonnet-5-5.";

const checkModelHint =
  "Checks that each open question reads on its own. A small model such as haiku is enough.";

const watchHint =
  "After a pull request is recorded, milepost checks its status on GitHub every 30 seconds for this long. 0 turns watching off. Up to 240.";

const retentionHint =
  "Days after an agent session ended before its long messages, tool results and tool inputs are replaced with a short note. The conversation, tool names and results stay. 0 keeps everything. Up to 3650.";

// The server's refusal, or "You are offline" for a save that never left the
// browser, instead of the browser's own fetch error.
function FieldError({ error }: { error: Error | null }) {
  if (!error) return null;
  return (
    <span className={styles.error} role="alert">
      {errorMessage(error)}
    </span>
  );
}

// A failure belongs to the value that was submitted, so editing ends it.
// Not while saving: a reset then would drop the pending state.
function clearError(update: { isError: boolean; reset: () => void }) {
  if (update.isError) update.reset();
}

// Its own mutation and form: the refine form's "Checking…" label belongs to
// the model probe, which saving only the watch time never runs.
function WatchField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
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
            disabled={loading}
            onChange={(changed) => {
              clearError(update);
              setDraft(changed.target.value);
            }}
          />{" "}
          minutes
        </div>
        <span className={styles.hint}>{watchHint}</span>
        <FieldError error={update.error} />
      </div>
      <SaveButton
        dirty={draft !== stored}
        draftKey={draft}
        update={update}
        ariaLabel="Save watch time"
        disabled={draft.trim() === "" || loading}
      />
    </form>
  );
}

// Its own mutation and form, like WatchField.
function RetentionField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
  const stored = String(settings.data?.agent_events_retention_days ?? 90);
  const [draft, setDraft] = useState(stored);
  const [synced, setSynced] = useState(stored);
  if (stored !== synced && !update.isPending) {
    setSynced(stored);
    setDraft(stored);
  }

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    update.mutate({ agent_events_retention_days: Number(draft) });
  }

  return (
    // noValidate: the server owns the range and its message is what is shown.
    <form className={styles.section} onSubmit={submit} noValidate>
      <div className={styles.field}>
        <label htmlFor="pref-events-retention">Agent output retention</label>
        <div>
          <input
            id="pref-events-retention"
            className={styles.input}
            type="number"
            min={0}
            max={3650}
            step={1}
            value={draft}
            disabled={loading}
            onChange={(changed) => {
              clearError(update);
              setDraft(changed.target.value);
            }}
          />{" "}
          days
        </div>
        <span className={styles.hint}>{retentionHint}</span>
        <FieldError error={update.error} />
      </div>
      <SaveButton
        dirty={draft !== stored}
        draftKey={draft}
        update={update}
        ariaLabel="Save retention"
        disabled={draft.trim() === "" || loading}
      />
    </form>
  );
}

// Saves on change like the project settings: one select has nothing to review.
function MergeMethodField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
  return (
    <div className={styles.section}>
      <div className={styles.field}>
        <label htmlFor="pref-merge-method">Merge method</label>
        <Select
          id="pref-merge-method"
          value={settings.data?.merge_method ?? ""}
          disabled={update.isPending || loading}
          onChange={(next) => update.mutate({ merge_method: next })}
          options={[
            {
              value: "",
              label: "Merge commit (default)",
              description: "Keeps every commit and adds a merge commit",
            },
            {
              value: "merge",
              label: "Merge commit",
              description: "Keeps every commit and adds a merge commit",
            },
            {
              value: "squash",
              label: "Squash and merge",
              description: "Combines the branch into one commit",
            },
            {
              value: "rebase",
              label: "Rebase and merge",
              description: "Replays the commits without a merge commit",
            },
          ]}
        />
        <span className={styles.hint}>
          How Merge and Merge and finish merge pull requests. A project can choose its own, and the
          merge dialogs can override it once.
        </span>
        <FieldError error={update.error} />
      </div>
    </div>
  );
}

// Saves as you type like the project's Launch template. Empty restores the
// built-in text, which the button does in one click.
function LaunchTemplateField() {
  const settings = useSettings();
  const refine = useRefineStatus();
  const update = useUpdateSettings();
  const data = settings.data;
  const stored = data?.launch_template ?? "";
  return (
    <div className={styles.section}>
      <div className={styles.field}>
        <span>Launch template</span>
        {/* Typing before the first fetch would be overwritten when it lands. */}
        {data && (
          <AutosaveInput
            className={styles.input}
            label="Launch template"
            multiline
            placeholder={data.launch_template_default}
            value={stored}
            save={(launch_template) => update.mutateAsync({ launch_template }).then(() => {})}
          />
        )}
        <span className={styles.hint}>
          Placeholders: {"{id}"}, {"{title}"}, {"{url}"}, {"{language}"} (the project's refine
          language, else the server's). The first prompt of Start agent and of automatic starts. A
          project can set its own. Empty uses the built-in text. Up to 4000 bytes.
        </span>
        {data && refine.data && (
          <output className={styles.preview} data-testid="server-launch-preview">
            {renderSampleLaunchText(
              stored || data.launch_template_default,
              refine.data.default_language,
            )}
          </output>
        )}
        <button
          type="button"
          className={styles.button}
          disabled={!data || stored === "" || update.isPending}
          onClick={() => update.mutate({ launch_template: "" })}
        >
          Reset to default
        </button>
        <FieldError error={update.error} />
      </div>
    </div>
  );
}

type AgentDraft = {
  backend: string;
  model: string;
  effort: string;
  mode: string;
  codexModel: string;
  codexEffort: string;
  codexMode: string;
};

// The unset option falls back to the config value, else to what the dialog
// does without one.
function unsetLabel(configValue: string | null | undefined, fallback: string): string {
  return configValue ? `${configValue} (config)` : fallback;
}

// Its own mutation and form, like WatchField. The settings are sent together
// because the server probes the model only when it changes.
function AgentDefaultsField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
  const data = settings.data;
  const stored: AgentDraft = {
    backend: data?.agent_backend ?? "",
    model: data?.agent_model ?? "",
    effort: data?.agent_effort ?? "",
    mode: data?.agent_mode ?? "",
    codexModel: data?.agent_codex_model ?? "",
    codexEffort: data?.agent_codex_effort ?? "",
    codexMode: data?.agent_codex_mode ?? "",
  };
  const storedKey = JSON.stringify(stored);
  const [draft, setDraft] = useState(stored);
  const [synced, setSynced] = useState(storedKey);
  if (storedKey !== synced && !update.isPending) {
    setSynced(storedKey);
    setDraft(stored);
  }

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    update.mutate({
      agent_backend: draft.backend,
      agent_model: draft.model,
      agent_effort: draft.effort,
      agent_mode: draft.mode,
      agent_codex_model: draft.codexModel,
      agent_codex_effort: draft.codexEffort,
      agent_codex_mode: draft.codexMode,
    });
  }

  const claude = BACKEND_CHOICES.claude;
  const codex = BACKEND_CHOICES.codex;

  // A Claude Code field and a Codex field are separate settings, because the
  // two backends offer different choices.
  const fields = [
    {
      key: "backend",
      label: "Agent backend",
      options: BACKENDS,
      optionLabel: backendLabel,
      unset: unsetLabel(data?.agent_backend_default, "Claude Code (default)"),
    },
    {
      key: "model",
      heading: "Claude Code",
      label: "Claude Code model",
      options: claude.models.slice(1),
      unset: unsetLabel(data?.agent_model_default, "Default"),
    },
    {
      key: "effort",
      label: "Claude Code effort",
      options: claude.efforts.slice(1),
      unset: unsetLabel(data?.agent_effort_default, "Default"),
    },
    {
      key: "mode",
      label: "Claude Code mode",
      options: claude.modes,
      unset: unsetLabel(data?.agent_mode_default, `${claude.modes[0]} (default)`),
    },
    {
      key: "codexModel",
      heading: "Codex",
      label: "Codex model",
      options: codex.models.slice(1),
      unset: unsetLabel(data?.agent_codex_model_default, "Default"),
    },
    {
      key: "codexEffort",
      label: "Codex effort",
      options: codex.efforts.slice(1),
      unset: unsetLabel(data?.agent_codex_effort_default, "Default"),
    },
    {
      key: "codexMode",
      label: "Codex mode",
      options: codex.modes,
      unset: unsetLabel(data?.agent_codex_mode_default, `${codex.modes[0]} (default)`),
    },
  ] as const;

  return (
    <form className={styles.section} onSubmit={submit}>
      <span className={styles.hint}>Agent defaults. Used to prefill the Start agent dialog.</span>
      {fields.map((field) => (
        <Fragment key={field.key}>
          {"heading" in field && <h4 className={styles.minorHeading}>{field.heading}</h4>}
          <div className={styles.field}>
            <label htmlFor={`pref-agent-${field.key}`}>{field.label}</label>
            <Select
              id={`pref-agent-${field.key}`}
              value={draft[field.key]}
              disabled={loading}
              onChange={(next) => {
                clearError(update);
                setDraft({ ...draft, [field.key]: next });
              }}
              options={[
                { value: "", label: field.unset },
                ...field.options.map((value) => ({
                  value,
                  label: "optionLabel" in field ? field.optionLabel(value as Backend) : value,
                })),
              ]}
            />
          </div>
        </Fragment>
      ))}
      <FieldError error={update.error} />
      <SaveButton
        dirty={JSON.stringify(draft) !== JSON.stringify(stored)}
        draftKey={JSON.stringify(draft)}
        update={update}
        ariaLabel="Save agent defaults"
        disabled={loading}
        pendingLabel="Checking…"
      />
    </form>
  );
}

// Saved on change, like a switch: there is nothing to type, so a Save button
// would only add a step. The effective value is the stored one, else the default.
function AutoResumeField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  const data = settings.data;
  const effective = data ? (data.agent_auto_resume ?? data.agent_auto_resume_default) : false;
  return (
    <div className={styles.section}>
      <div className={styles.field}>
        <label htmlFor="pref-agent-auto-resume">
          <input
            id="pref-agent-auto-resume"
            type="checkbox"
            checked={effective}
            disabled={data === undefined || update.isPending}
            onChange={(changed) => update.mutate({ agent_auto_resume: changed.target.checked })}
          />{" "}
          Resume agents after the usage limit resets
        </label>
        <FieldError error={update.error} />
      </div>
    </div>
  );
}

const autoStartDelayHint =
  "Automatic refine starts on a task this long after its last title or body edit. A duration such as 10m or 1h, at least 1m. Empty uses the default.";

// Its own mutation and form: the delay is only validated, never probed, so it
// works while refine is unavailable and never shows "Checking…".
function RefineAutoStartDelayField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
  const stored = settings.data?.refine_auto_start_delay ?? "";
  const [draft, setDraft] = useState(stored);
  const [synced, setSynced] = useState(stored);
  if (stored !== synced && !update.isPending) {
    setSynced(stored);
    setDraft(stored);
  }
  const placeholder = settings.data
    ? `${settings.data.refine_auto_start_delay_default} (default)`
    : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = draft.trim();
    setDraft(value);
    update.mutate({ refine_auto_start_delay: value });
  }

  return (
    <form className={styles.section} onSubmit={submit}>
      <div className={styles.field}>
        <label htmlFor="pref-refine-auto-start-delay">Refine auto start delay</label>
        <input
          id="pref-refine-auto-start-delay"
          className={styles.input}
          value={draft}
          placeholder={placeholder}
          disabled={loading}
          onChange={(changed) => {
            clearError(update);
            setDraft(changed.target.value);
          }}
        />
        <span className={styles.hint}>{autoStartDelayHint}</span>
        <FieldError error={update.error} />
      </div>
      <SaveButton
        dirty={draft.trim() !== stored}
        draftKey={draft}
        update={update}
        ariaLabel="Save refine auto start delay"
        disabled={loading}
      />
    </form>
  );
}

const autoStartLimitHint =
  "The most tasks automatic refine starts every 30 seconds, oldest edit first. A low number keeps a long backlog from being rewritten all at once. 1 to 20. Empty uses the default.";

// Its own mutation and form, like the delay: only validated, never probed.
function RefineAutoStartLimitField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
  const stored = settings.data?.refine_auto_start_limit;
  const storedText = stored == null ? "" : String(stored);
  const [draft, setDraft] = useState(storedText);
  const [synced, setSynced] = useState(storedText);
  if (storedText !== synced && !update.isPending) {
    setSynced(storedText);
    setDraft(storedText);
  }
  const placeholder = settings.data
    ? `${settings.data.refine_auto_start_limit_default} (default)`
    : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    // Empty clears the stored value, which the server reads as 0.
    update.mutate({ refine_auto_start_limit: draft.trim() === "" ? 0 : Number(draft) });
  }

  return (
    // noValidate: the server owns the range and its message is what is shown.
    <form className={styles.section} onSubmit={submit} noValidate>
      <div className={styles.field}>
        <label htmlFor="pref-refine-auto-start-limit">Refine auto start limit</label>
        <input
          id="pref-refine-auto-start-limit"
          className={styles.input}
          type="number"
          min={1}
          max={20}
          step={1}
          value={draft}
          placeholder={placeholder}
          disabled={loading}
          onChange={(changed) => {
            clearError(update);
            setDraft(changed.target.value);
          }}
        />
        <span className={styles.hint}>{autoStartLimitHint}</span>
        <FieldError error={update.error} />
      </div>
      <SaveButton
        dirty={draft.trim() !== storedText}
        draftKey={draft}
        update={update}
        ariaLabel="Save refine auto start limit"
        disabled={loading}
      />
    </form>
  );
}

const autoFallbackHint =
  "When a task's automatic refine hits the usage limit of its Backend, it runs again on this one instead. Tasks started this way get a comment saying so. Manual refine never switches.";

// Its own mutation and form, like the limit: the server stores a list in
// priority order, and with two Backends one choice is all that can matter.
function RefineAutoFallbackField() {
  const settings = useSettings();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
  const stored = settings.data?.refine_auto_fallbacks?.[0] ?? "";
  const [draft, setDraft] = useState(stored);
  const [synced, setSynced] = useState(stored);
  if (stored !== synced && !update.isPending) {
    setSynced(stored);
    setDraft(stored);
  }

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    update.mutate({ refine_auto_fallbacks: draft === "" ? [] : [draft] });
  }

  return (
    <form className={styles.section} onSubmit={submit} noValidate>
      <div className={styles.field}>
        <label htmlFor="pref-refine-auto-fallback">Refine auto fallback Backend</label>
        <Select
          id="pref-refine-auto-fallback"
          value={draft}
          disabled={loading}
          onChange={(next) => {
            clearError(update);
            setDraft(next);
          }}
          options={[
            { value: "", label: "None" },
            ...BACKENDS.map((choice) => ({ value: choice, label: backendLabel(choice) })),
          ]}
        />
        <span className={styles.hint}>{autoFallbackHint}</span>
        <FieldError error={update.error} />
      </div>
      <SaveButton
        dirty={draft !== stored}
        draftKey={draft}
        update={update}
        ariaLabel="Save refine auto fallback Backend"
        disabled={loading}
      />
    </form>
  );
}

// Its own mutation and form so a rejected check model never shows under the
// refine model, and saving one does not overwrite the other's draft.
function RefineCheckModelField() {
  const settings = useSettings();
  const refine = useRefineStatus();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
  const stored = settings.data?.refine_check_model ?? "";
  const [draft, setDraft] = useState(stored);
  const [synced, setSynced] = useState(stored);
  if (stored !== synced && !update.isPending) {
    setSynced(stored);
    setDraft(stored);
  }

  const refusal = claudeRefusal(refine.data);
  const unavailable = refusal !== undefined;
  // The server always sends the default, so only the loading state has none.
  const placeholder = settings.data
    ? `${settings.data.refine_check_model_default} (default)`
    : undefined;

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = draft.trim();
    // Shows what is sent: the stored value may equal it, so no re-sync would.
    setDraft(value);
    update.mutate({ refine_check_model: value });
  }

  return (
    <form className={styles.section} onSubmit={submit}>
      <div className={styles.field}>
        <label htmlFor="pref-refine-check-model">Claude Code refine check model</label>
        <input
          id="pref-refine-check-model"
          className={styles.input}
          value={draft}
          placeholder={placeholder}
          disabled={unavailable || loading}
          onChange={(changed) => {
            clearError(update);
            setDraft(changed.target.value);
          }}
        />
        <span className={styles.hint}>{refusal ? refusal.reason : checkModelHint}</span>
        <FieldError error={update.error} />
      </div>
      <SaveButton
        dirty={draft.trim() !== stored}
        draftKey={draft}
        update={update}
        ariaLabel="Save refine check model"
        disabled={unavailable || loading}
        pendingLabel="Checking…"
      />
    </form>
  );
}

type RefineStatus = NonNullable<ReturnType<typeof useRefineStatus>["data"]>;

// Why the Claude model fields cannot be used, or undefined. On a runner list
// Claude Code itself has to be there. Without a list the fields stay usable
// while the server has any CLI, so a stored model can still be cleared.
function claudeRefusal(status: RefineStatus | undefined): { reason?: string } | undefined {
  if (status?.available === false) return { reason: status.reason };
  const claude = status?.backends?.find((entry) => entry.name === "claude");
  return status?.runner_list && claude?.available === false ? { reason: claude.reason } : undefined;
}

const codexModelHint =
  "A Codex model such as gpt-5.5. Empty lets Codex choose. Claude aliases such as sonnet do not apply.";

// The Codex counterparts of the two Claude model fields. They are kept apart
// because a Claude alias means nothing to Codex.
function CodexModelField({
  field,
  label,
  id,
}: {
  field: "refine_codex_model" | "refine_codex_check_model";
  label: string;
  id: string;
}) {
  const settings = useSettings();
  const refine = useRefineStatus();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
  const stored = settings.data?.[field] ?? "";
  const [draft, setDraft] = useState(stored);
  const [synced, setSynced] = useState(stored);
  if (stored !== synced && !update.isPending) {
    setSynced(stored);
    setDraft(stored);
  }

  const codex = refine.data?.backends?.find((entry) => entry.name === "codex");
  const unavailable = codex?.available === false;
  const modelDefault = settings.data?.[`${field}_default`];
  const placeholder = modelDefault ? `${modelDefault} (default)` : "Codex default";

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = draft.trim();
    setDraft(value);
    update.mutate({ [field]: value });
  }

  return (
    <form className={styles.section} onSubmit={submit}>
      <div className={styles.field}>
        <label htmlFor={id}>{label}</label>
        <input
          id={id}
          className={styles.input}
          value={draft}
          placeholder={placeholder}
          disabled={unavailable || loading}
          onChange={(changed) => {
            clearError(update);
            setDraft(changed.target.value);
          }}
        />
        <span className={styles.hint}>{unavailable ? codex?.reason : codexModelHint}</span>
        <FieldError error={update.error} />
      </div>
      <SaveButton
        dirty={draft.trim() !== stored}
        draftKey={draft}
        update={update}
        ariaLabel={`Save ${label.toLowerCase()}`}
        disabled={unavailable || loading}
        pendingLabel="Checking…"
      />
    </form>
  );
}

function LightModelField({ backend }: { backend: "claude" | "codex" }) {
  const settings = useSettings();
  const refine = useRefineStatus();
  const update = useUpdateSettings();
  const field = backend === "claude" ? "refine_light_model" : "refine_codex_light_model";
  const label =
    backend === "claude"
      ? "Claude Code refine lightweight model"
      : "Codex refine lightweight model";
  const id = `pref-${field}`;
  const loading = settings.data === undefined;
  const stored = settings.data?.[field] ?? settings.data?.[`${field}_default`] ?? "";
  const [draft, setDraft] = useState(stored);
  const [synced, setSynced] = useState(stored);
  if (stored !== synced && !update.isPending) {
    setSynced(stored);
    setDraft(stored);
  }
  const status = refine.data?.backends?.find((entry) => entry.name === backend);
  const refusal =
    backend === "claude"
      ? claudeRefusal(refine.data)
      : status?.available === false
        ? { reason: status.reason }
        : undefined;
  const unavailable = refusal !== undefined;
  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = draft.trim();
    setDraft(value);
    update.mutate({ [field]: value });
  }
  return (
    <form className={styles.section} onSubmit={submit}>
      <div className={styles.field}>
        <label htmlFor={id}>{label}</label>
        <input
          id={id}
          className={styles.input}
          value={draft}
          disabled={unavailable || loading}
          onChange={(event) => {
            clearError(update);
            setDraft(event.target.value);
          }}
        />
        <span className={styles.hint}>
          {refusal
            ? refusal.reason
            : "Used for simple tasks. Clear to disable automatic model selection."}
        </span>
        <FieldError error={update.error} />
      </div>
      <SaveButton
        dirty={draft.trim() !== stored}
        draftKey={draft}
        update={update}
        ariaLabel={`Save ${label.toLowerCase()}`}
        disabled={unavailable || loading}
        pendingLabel="Checking…"
      />
    </form>
  );
}

export function ServerSection() {
  const settings = useSettings();
  const refine = useRefineStatus();
  const update = useUpdateSettings();
  // Typing before the first fetch would be overwritten when it lands.
  const loading = settings.data === undefined;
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

  const refusal = claudeRefusal(refine.data);
  const unavailable = refusal !== undefined;
  const modelDefault = settings.data?.refine_model_default;
  const placeholder = modelDefault ? `${modelDefault} (default)` : "Claude Code default";

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    const value = draft.trim();
    setDraft(value);
    update.mutate({ refine_model: value });
  }

  return (
    <section id="server" className={styles.group} aria-labelledby="pref-server-heading">
      <h2 id="pref-server-heading" className={styles.groupHeading}>
        Server
      </h2>
      <span className={styles.hint}>Stored on the server and shared by every device.</span>
      <h3 className={styles.subheading}>Refine</h3>
      <form className={styles.section} onSubmit={submit}>
        <div className={styles.field}>
          <label htmlFor="pref-refine-model">Claude Code refine model</label>
          <input
            id="pref-refine-model"
            className={styles.input}
            value={draft}
            placeholder={placeholder}
            disabled={unavailable || loading}
            onChange={(changed) => {
              clearError(update);
              setDraft(changed.target.value);
            }}
          />
          <span className={styles.hint}>{refusal ? refusal.reason : modelHint}</span>
          <FieldError error={update.error} />
        </div>
        <SaveButton
          dirty={draft.trim() !== stored}
          draftKey={draft}
          update={update}
          disabled={unavailable || loading}
          pendingLabel="Checking…"
        />
      </form>
      <RefineCheckModelField />
      <LightModelField backend="claude" />
      <CodexModelField
        field="refine_codex_model"
        label="Codex refine model"
        id="pref-refine-codex-model"
      />
      <CodexModelField
        field="refine_codex_check_model"
        label="Codex refine check model"
        id="pref-refine-codex-check-model"
      />
      <LightModelField backend="codex" />
      <RefineAutoStartDelayField />
      <RefineAutoStartLimitField />
      <RefineAutoFallbackField />
      <h3 className={styles.subheading}>Agent</h3>
      <AgentDefaultsField />
      <AutoResumeField />
      <LaunchTemplateField />
      <AutoStartSection />
      <h3 className={styles.subheading}>Pull requests</h3>
      <WatchField />
      <MergeMethodField />
      <h3 className={styles.subheading}>Agent history</h3>
      <RetentionField />
    </section>
  );
}
