import { useState, type SubmitEvent } from "react";
import { useUpdateSettings } from "../../api/mutations";
import { useProjects, useSettings } from "../../api/queries";
import type { components } from "../../api/schema";
import { appUrl } from "../../lib/base";
import { renderSampleLaunchText } from "../../lib/launchText";
import {
  BACKENDS,
  BACKEND_CHOICES,
  asBackend,
  backendLabel,
  choiceLabel,
  type Backend,
} from "../agent/choices";
import { OverrideControls } from "./AutoStartOverride";
import { SaveButton } from "./SaveButton";
import styles from "./PreferencesScreen.module.css";

type Schemas = components["schemas"];
type Draft = Schemas["AutoStartSettings"];
type Window = Schemas["AutoStartWindow"];
type Fallback = Schemas["AutoStartBackend"];

const DAYS = [
  ["mon", "Mon"],
  ["tue", "Tue"],
  ["wed", "Wed"],
  ["thu", "Thu"],
  ["fri", "Fri"],
  ["sat", "Sat"],
  ["sun", "Sun"],
] as const;

// "" is the backend default, which the server accepts for the mode too.
function modeChoices(backend: Backend): readonly string[] {
  return ["", ...BACKEND_CHOICES[backend].modes];
}

const WEEKDAYS = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];

const pad = (value: number) => String(value).padStart(2, "0");

// The instant shifted by the server's offset, so its UTC getters read as the
// server's wall clock whatever zone the browser is in.
function serverTime(iso: string, offsetMinutes: number): Date {
  return new Date(new Date(iso).getTime() + offsetMinutes * 60000);
}

function clock(date: Date): string {
  return `${pad(date.getUTCHours())}:${pad(date.getUTCMinutes())}`;
}

function offsetLabel(offsetMinutes: number): string {
  const abs = Math.abs(offsetMinutes);
  const sign = offsetMinutes < 0 ? "-" : "+";
  return `UTC${sign}${pad(Math.floor(abs / 60))}:${pad(abs % 60)}`;
}

function zoneNote(status: Schemas["AutoStartStatus"] | undefined): string {
  if (status === undefined) return "";
  const offset = offsetLabel(status.utc_offset_minutes);
  const zone = status.time_zone === "" ? offset : `${status.time_zone} (${offset})`;
  return `Times are in the server's time zone: ${zone}.`;
}

// An active scheduler has a reason only while it runs on a lower priority
// backend because the first one is at its usage limit.
function reasonSuffix(status: Schemas["AutoStartStatus"]): string {
  return status.reason === "" ? "" : `, ${status.reason}`;
}

function statusText(status: Schemas["AutoStartStatus"] | undefined): string {
  if (status === undefined) return "";
  const offset = status.utc_offset_minutes;
  const until = status.until === null ? "" : clock(serverTime(status.until, offset));
  if (status.override != null) {
    // The override's end, not the window's, is the time that matters now.
    const ends = clock(serverTime(status.override.until, offset));
    const head = `Manually ${status.override.mode} until ${ends}`;
    if (status.state === "active")
      return `${head}, ${status.working} of ${status.max_working} working${reasonSuffix(status)}`;
    if (status.state === "stopped") return `${head}, stopped: ${status.reason}`;
    if (status.state === "unavailable")
      return `${head}, agent sessions are not available: ${status.reason}`;
    return head;
  }
  switch (status.state) {
    case "active":
      return `Active until ${until}, ${status.working} of ${status.max_working} working${reasonSuffix(status)}`;
    case "stopped":
      return until === ""
        ? `Stopped: ${status.reason}`
        : `Stopped until ${until}: ${status.reason}`;
    case "waiting": {
      if (status.next === null) return "No window set";
      const next = serverTime(status.next, offset);
      return `Next window: ${WEEKDAYS[next.getUTCDay()]} ${clock(next)}`;
    }
    case "unavailable":
      return `Agent sessions are not available: ${status.reason}`;
    default:
      return "Off";
  }
}

const promptHint = `Placeholders: {id}, {title}, {url}. This is separate from the Launch template under This browser, which automatic starts do not use.`;

// Its own form and mutation like the watch time: saving it never runs the
// refine model probe.
export function AutoStartSection() {
  const settings = useSettings();
  const projects = useProjects();
  const update = useUpdateSettings();
  const stored = settings.data?.agent_auto_start;
  const [draft, setDraft] = useState<Draft | undefined>(stored);
  const [synced, setSynced] = useState(JSON.stringify(stored));

  // Follows the server unless a save is in flight, as the other fields do.
  if (JSON.stringify(stored) !== synced && !update.isPending) {
    setSynced(JSON.stringify(stored));
    setDraft(stored);
  }

  if (draft === undefined) return null;
  const windows = draft.windows ?? [];
  const chosen = draft.project_ids ?? [];

  function change(patch: Partial<Draft>) {
    setDraft((current) => (current === undefined ? current : { ...current, ...patch }));
  }

  // "" in a saved setting is Claude Code. The other backend's model, effort
  // and mode are not valid here, so a switch starts them over.
  const backend = asBackend(draft.backend) ?? "claude";

  function changeBackend(next: Backend) {
    if (next === backend) return;
    change({
      backend: next,
      model: "",
      effort: "",
      permission_mode: next === "codex" ? "workspace-write" : "auto",
    });
  }

  const fallbacks = draft.fallbacks ?? [];
  const used = [backend, ...fallbacks.map((fallback) => asBackend(fallback.backend))];
  const unused = BACKENDS.filter((choice) => !used.includes(choice));

  function changeFallback(index: number, patch: Partial<Fallback>) {
    change({
      fallbacks: fallbacks.map((fallback, at) =>
        at === index ? { ...fallback, ...patch } : fallback,
      ),
    });
  }

  function addFallback() {
    const next = unused[0];
    if (next === undefined) return;
    change({
      fallbacks: [
        ...fallbacks,
        {
          backend: next,
          model: "",
          effort: "",
          permission_mode: next === "codex" ? "workspace-write" : "auto",
        },
      ],
    });
  }

  function changeWindow(index: number, patch: Partial<Window>) {
    change({
      windows: windows.map((window, at) => (at === index ? { ...window, ...patch } : window)),
    });
  }

  function toggleDay(index: number, day: string, on: boolean) {
    const days = windows[index]?.days ?? [];
    changeWindow(index, {
      days: on ? [...days, day] : days.filter((existing) => existing !== day),
    });
  }

  function toggleProject(id: string, on: boolean) {
    change({ project_ids: on ? [...chosen, id] : chosen.filter((existing) => existing !== id) });
  }

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    if (draft === undefined) return;
    // The server builds {url} for the prompt from this, so every save sends it.
    update.mutate({ agent_auto_start: { ...draft, app_url: appUrl("/") } });
  }

  return (
    // noValidate: the server owns the rules and its message is what is shown.
    <form className={styles.section} onSubmit={submit} noValidate>
      <h4 className={styles.minorHeading}>Agent auto start</h4>
      <div className={styles.field}>
        <label>
          <input
            type="checkbox"
            checked={draft.enabled}
            onChange={(changed) => change({ enabled: changed.target.checked })}
          />{" "}
          Start agents on Todo tasks automatically
        </label>
        <span className={styles.hint}>{statusText(settings.data?.agent_auto_start_status)}</span>
      </div>
      <OverrideControls override={settings.data?.agent_auto_start_status.override} />
      <div className={styles.field}>
        {windows.map((window, index) => (
          <fieldset
            // Rows have no identity of their own, so the index is the key.
            key={index}
            className={styles.fieldset}
            aria-label={`Window ${index + 1}`}
          >
            {DAYS.map(([key, label]) => (
              <label key={key} className={styles.radio}>
                <input
                  type="checkbox"
                  checked={(window.days ?? []).includes(key)}
                  onChange={(changed) => toggleDay(index, key, changed.target.checked)}
                />
                {label}
              </label>
            ))}
            <label>
              Start{" "}
              <input
                type="time"
                className={styles.input}
                value={window.start}
                onChange={(changed) => changeWindow(index, { start: changed.target.value })}
              />
            </label>
            <label>
              End{" "}
              <input
                type="time"
                className={styles.input}
                value={window.end}
                onChange={(changed) => changeWindow(index, { end: changed.target.value })}
              />
            </label>
            <button
              type="button"
              className={styles.button}
              onClick={() => change({ windows: windows.filter((_, at) => at !== index) })}
            >
              Remove window
            </button>
          </fieldset>
        ))}
        <div>
          <button
            type="button"
            className={styles.button}
            onClick={() =>
              change({
                windows: [
                  ...windows,
                  { days: DAYS.map(([key]) => key), start: "01:00", end: "06:00" },
                ],
              })
            }
          >
            Add window
          </button>
        </div>
        <span className={styles.hint}>{zoneNote(settings.data?.agent_auto_start_status)}</span>
      </div>
      <div className={styles.field}>
        <label>
          At most{" "}
          <input
            className={styles.input}
            type="number"
            min={1}
            max={10}
            step={1}
            value={draft.max_working}
            onChange={(changed) => change({ max_working: Number(changed.target.value) })}
          />{" "}
          agents working at once
        </label>
      </div>
      <fieldset className={styles.fieldset}>
        <legend>Projects</legend>
        {(projects.data ?? []).map((project) => {
          const noRepo = !project.repo_path;
          return (
            <label key={project.id} className={styles.radio}>
              <input
                type="checkbox"
                disabled={noRepo}
                checked={chosen.includes(project.id)}
                onChange={(changed) => toggleProject(project.id, changed.target.checked)}
              />
              {project.prefix} {project.name}
              {noRepo && " (No repository path)"}
            </label>
          );
        })}
      </fieldset>
      <div className={styles.field}>
        <label htmlFor="pref-auto-prompt">Prompt</label>
        <textarea
          id="pref-auto-prompt"
          className={styles.input}
          rows={3}
          value={draft.prompt}
          onChange={(changed) => change({ prompt: changed.target.value })}
        />
        <span className={styles.hint}>{promptHint}</span>
        <output className={styles.preview} data-testid="auto-prompt-preview">
          {renderSampleLaunchText(draft.prompt)}
        </output>
      </div>
      <div className={styles.field}>
        <label htmlFor="pref-auto-backend">Backend</label>
        <select
          id="pref-auto-backend"
          className={styles.input}
          value={backend}
          onChange={(changed) => changeBackend(changed.target.value as Backend)}
        >
          {BACKENDS.map((choice) => (
            <option key={choice} value={choice}>
              {backendLabel(choice)}
            </option>
          ))}
        </select>
      </div>
      {(
        [
          ["Model", "model", BACKEND_CHOICES[backend].models],
          ["Effort", "effort", BACKEND_CHOICES[backend].efforts],
          ["Mode", "permission_mode", modeChoices(backend)],
        ] as const
      ).map(([label, key, choices]) => (
        <div key={key} className={styles.field}>
          <label htmlFor={`pref-auto-${key}`}>{label}</label>
          <select
            id={`pref-auto-${key}`}
            className={styles.input}
            value={draft[key]}
            onChange={(changed) => change({ [key]: changed.target.value })}
          >
            {choices.map((choice) => (
              <option key={choice} value={choice}>
                {choiceLabel(choice)}
              </option>
            ))}
          </select>
        </div>
      ))}
      {fallbacks.map((fallback, index) => {
        const fallbackBackend = asBackend(fallback.backend) ?? "claude";
        const name = `Fallback ${index + 1}`;
        return (
          <fieldset
            // Rows have no identity of their own, so the index is the key.
            key={index}
            className={styles.fieldset}
            aria-label={name}
          >
            <legend>{name}, used while the ones above are at their usage limit</legend>
            <label>
              {name} backend{" "}
              <select
                className={styles.input}
                value={fallbackBackend}
                onChange={(changed) => {
                  const next = changed.target.value as Backend;
                  changeFallback(index, {
                    backend: next,
                    model: "",
                    effort: "",
                    permission_mode: next === "codex" ? "workspace-write" : "auto",
                  });
                }}
              >
                {BACKENDS.filter(
                  (choice) => choice === fallbackBackend || !used.includes(choice),
                ).map((choice) => (
                  <option key={choice} value={choice}>
                    {backendLabel(choice)}
                  </option>
                ))}
              </select>
            </label>
            {(
              [
                ["model", "model", BACKEND_CHOICES[fallbackBackend].models],
                ["effort", "effort", BACKEND_CHOICES[fallbackBackend].efforts],
                ["mode", "permission_mode", modeChoices(fallbackBackend)],
              ] as const
            ).map(([label, key, choices]) => (
              <label key={key}>
                {name} {label}{" "}
                <select
                  className={styles.input}
                  value={fallback[key]}
                  onChange={(changed) => changeFallback(index, { [key]: changed.target.value })}
                >
                  {choices.map((choice) => (
                    <option key={choice} value={choice}>
                      {choiceLabel(choice)}
                    </option>
                  ))}
                </select>
              </label>
            ))}
            <button
              type="button"
              className={styles.button}
              onClick={() => change({ fallbacks: fallbacks.filter((_, at) => at !== index) })}
            >
              Remove {name.toLowerCase()}
            </button>
          </fieldset>
        );
      })}
      {unused.length > 0 && (
        <div>
          <button type="button" className={styles.button} onClick={addFallback}>
            Add fallback backend
          </button>
        </div>
      )}
      {update.error && (
        <span className={styles.error} role="alert">
          {update.error.message}
        </span>
      )}
      <SaveButton
        dirty={JSON.stringify(draft) !== JSON.stringify(stored)}
        draftKey={JSON.stringify(draft)}
        update={update}
        ariaLabel="Save auto start"
      />
    </form>
  );
}
