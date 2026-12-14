import { useState, type SubmitEvent } from "react";
import {
  errorMessage,
  useCreateWorkKind,
  useDeleteWorkKind,
  useUpdateWorkKind,
} from "../../api/mutations";
import { useWorkKinds } from "../../api/queries";
import type { WorkKind, WorkKindPreset } from "../../api/types";
import { AutosaveInput } from "../../components/AutosaveInput";
import styles from "./PreferencesScreen.module.css";

// Server-wide kinds of work (design: work kinds 2.2). A project opts into them
// in its settings; this screen only defines them.
export function WorkKindsSection() {
  const kinds = useWorkKinds();
  const create = useCreateWorkKind();
  const [name, setName] = useState("");
  const defined = kinds.data?.work_kinds ?? [];
  const presets = (kinds.data?.presets ?? []).filter(
    (preset) => !defined.some((kind) => kind.name.toLowerCase() === preset.name.toLowerCase()),
  );

  function submit(event: SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    if (name.trim() === "") return;
    create.mutate({ name: name.trim() }, { onSuccess: () => setName("") });
  }

  function addPreset(preset: WorkKindPreset) {
    create.mutate({
      name: preset.name,
      color: preset.color,
      description: preset.description,
      refine_instructions: preset.refine_instructions,
      agent_instructions: preset.agent_instructions,
      skip_auto_start: preset.skip_auto_start,
    });
  }

  return (
    <section id="work-kinds" className={styles.group} aria-labelledby="pref-work-kinds-heading">
      <h2 id="pref-work-kinds-heading" className={styles.groupHeading}>
        Work kinds
      </h2>
      <span className={styles.hint}>
        Kinds of work that need other instructions than building something new, such as reviewing a
        pull request. Each is a label: a project that uses it (project settings) lets refine pick
        the label and follow the refine instructions, and Start agent and automatic starts add the
        agent instructions for tasks with the label. Text fields save by themselves.
      </span>
      {defined.map((kind) => (
        <WorkKindEditor key={kind.id} kind={kind} />
      ))}
      {presets.length > 0 && (
        <div className={styles.field}>
          <span>Presets</span>
          <div>
            {presets.map((preset) => (
              <button
                key={preset.name}
                type="button"
                className={styles.button}
                disabled={create.isPending}
                title={preset.description}
                onClick={() => addPreset(preset)}
              >
                Add {preset.name}
              </button>
            ))}
          </div>
        </div>
      )}
      <form className={styles.field} onSubmit={submit}>
        <label htmlFor="pref-work-kind-name">New work kind</label>
        <div>
          <input
            id="pref-work-kind-name"
            className={styles.input}
            value={name}
            placeholder="Label name"
            onChange={(changed) => {
              if (create.isError) create.reset();
              setName(changed.target.value);
            }}
          />{" "}
          <button
            type="submit"
            className={styles.button}
            disabled={create.isPending || name.trim() === ""}
          >
            Add
          </button>
        </div>
        {create.error && (
          <span className={styles.error} role="alert">
            {errorMessage(create.error)}
          </span>
        )}
      </form>
    </section>
  );
}

function WorkKindEditor({ kind }: { kind: WorkKind }) {
  // Autosave reports its own failures (see useAutosave).
  const update = useUpdateWorkKind({ quiet: true });
  const remove = useDeleteWorkKind();
  const save =
    (field: "name" | "color" | "description" | "refine_instructions" | "agent_instructions") =>
    (value: string) =>
      update.mutateAsync({ id: kind.id, patch: { [field]: value } }).then(() => {});
  const label = (what: string) => `${kind.name} ${what}`;

  return (
    <div className={styles.section} data-testid={`work-kind-${kind.name}`}>
      <h3 className={styles.minorHeading}>{kind.name}</h3>
      <div className={styles.field}>
        <span>Name</span>
        <AutosaveInput
          className={styles.input}
          label={label("name")}
          required
          value={kind.name}
          save={save("name")}
        />
        <span className={styles.hint}>
          The label name. Projects that use the kind follow a rename; existing labels keep theirs.
        </span>
      </div>
      <div className={styles.field}>
        <span>Color</span>
        <AutosaveInput
          className={styles.input}
          label={label("color")}
          placeholder="#rrggbb"
          value={kind.color}
          save={save("color")}
        />
      </div>
      <div className={styles.field}>
        <span>Description</span>
        <AutosaveInput
          className={styles.input}
          label={label("description")}
          value={kind.description}
          save={save("description")}
        />
        <span className={styles.hint}>Refine reads it to decide when to pick the label.</span>
      </div>
      <div className={styles.field}>
        <span>Refine instructions</span>
        <AutosaveInput
          className={styles.input}
          label={label("refine instructions")}
          multiline
          value={kind.refine_instructions}
          save={save("refine_instructions")}
        />
        <span className={styles.hint}>
          Followed by refine when it picks the label or the task already has it. Up to 4000 bytes.
        </span>
      </div>
      <div className={styles.field}>
        <span>Agent instructions</span>
        <AutosaveInput
          className={styles.input}
          label={label("agent instructions")}
          multiline
          value={kind.agent_instructions}
          save={save("agent_instructions")}
        />
        <span className={styles.hint}>
          Added after the Launch template for tasks with the label. Up to 4000 bytes.
        </span>
      </div>
      <div className={styles.field}>
        <label>
          <input
            type="checkbox"
            checked={kind.skip_auto_start}
            disabled={update.isPending}
            onChange={(changed) =>
              update.mutate({ id: kind.id, patch: { skip_auto_start: changed.target.checked } })
            }
          />{" "}
          Leave out of automatic starts
        </label>
        <span className={styles.hint}>
          Tasks with the label are not picked by auto start. Start agent and bulk start still take
          them.
        </span>
      </div>
      <div>
        <button
          type="button"
          className={`${styles.button} ${styles.danger}`}
          disabled={remove.isPending}
          onClick={() => {
            if (!window.confirm(`Delete the work kind "${kind.name}"? Projects stop using it.`))
              return;
            remove.mutate(kind.id);
          }}
        >
          Delete
        </button>
      </div>
    </div>
  );
}
