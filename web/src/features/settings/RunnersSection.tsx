import { Link } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Check, TriangleAlert } from "lucide-react";
import { useEffect, useState } from "react";
import { errorMessage, useSetProjectRunners } from "../../api/mutations";
import { queryKeys, useProjectRunners, useRunners } from "../../api/queries";
import type { Project, ProjectRunner, ProjectRunnerInput } from "../../api/types";
import { AutosaveInput } from "../../components/AutosaveInput";
import { Select } from "../../components/Select";
import { Skeleton } from "../../components/Skeleton";
import { repoPathText } from "../../lib/repoPath";
import { RunnerOrderList } from "../runners/RunnerOrderList";
import { LOCAL_RUNNER, runnerLabel, runnerStatusText } from "../runners/runnerText";
import own from "./RunnersSection.module.css";
import styles from "./SettingsScreen.module.css";

// What the runner found at the path. The check runs on the runner, so it can
// be missing for a while after the path was saved.
function PathCheck({ runner }: { runner: ProjectRunner }) {
  const check = runner.check;
  if (check === undefined || check.path !== runner.repo_path) {
    return <span className={own.check}>Not checked yet</span>;
  }
  return check.ok ? (
    <span className={own.check} data-ok>
      <Check size={14} aria-hidden /> Repository found
    </span>
  ) : (
    <span className={own.check} data-bad>
      <TriangleAlert size={14} aria-hidden /> {check.error}
    </span>
  );
}

// A runner is only saved together with its path, so the path is asked first.
function AddPath({
  name,
  busy,
  onAdd,
  onCancel,
}: {
  name: string;
  busy: boolean;
  onAdd(path: string): void;
  onCancel(): void;
}) {
  const [path, setPath] = useState("");
  return (
    <form
      className={own.adding}
      onSubmit={(event) => {
        event.preventDefault();
        onAdd(path.trim());
      }}
    >
      <label className={own.field}>
        Repository path on {name}
        <input
          className={styles.input}
          value={path}
          placeholder="/Users/me/src/project"
          onChange={(event) => setPath(event.target.value)}
          autoFocus
          required
        />
      </label>
      <button type="submit" className={styles.button} disabled={busy || path.trim() === ""}>
        Add
      </button>
      <button type="button" className={styles.button} onClick={onCancel}>
        Cancel
      </button>
    </form>
  );
}

export function RunnersSection({ project }: { project: Project }) {
  const all = useRunners();
  const chosen = useProjectRunners(project.prefix);
  const save = useSetProjectRunners(project.prefix);
  const [adding, setAdding] = useState<string | null>(null);
  // A runner adds itself when it has made the repository, which the project
  // list is the first to show.
  const qc = useQueryClient();
  const paths = repoPathText(project);
  useEffect(() => {
    void qc.invalidateQueries({ queryKey: queryKeys.projectRunners(project.prefix) });
  }, [qc, project.prefix, paths]);
  const list = chosen.data;
  if (list === undefined || all.data === undefined) {
    const error = chosen.error ?? all.error;
    return (
      <section className={styles.section} aria-labelledby="project-runners-heading">
        <h2 id="project-runners-heading" className={styles.sectionHeading}>
          Runners
        </h2>
        {error === null ? (
          <Skeleton rows={2} />
        ) : (
          <p role="alert" className={own.error}>
            Could not load runners: {errorMessage(error)}
          </p>
        )}
      </section>
    );
  }

  // The path of the server's own machine is the project's repository path.
  const input = (names: string[], paths: Record<string, string> = {}): ProjectRunnerInput[] =>
    names.map((name) => {
      if (name === LOCAL_RUNNER) return { runner: name };
      const path = paths[name] ?? list.find((runner) => runner.name === name)?.repo_path ?? "";
      return { runner: name, ...(path !== "" && { repo_path: path }) };
    });
  const names = list.map((runner) => runner.name);
  const rest = all.data.filter((runner) => !names.includes(runner.name));

  return (
    <section className={styles.section} aria-labelledby="project-runners-heading">
      <h2 id="project-runners-heading" className={styles.sectionHeading}>
        Runners
      </h2>
      <span className={styles.hint}>
        The machines that work on this project. New work goes to the first one that is online. A
        session stays on the runner it started on. With none listed everything runs on this server.
      </span>
      {names.length > 0 && (
        <RunnerOrderList
          label="Runners of this project"
          names={names}
          disabled={save.isPending}
          onChange={(next) => save.mutate(input(next))}
        >
          {(name) => {
            const runner = list.find((entry) => entry.name === name);
            if (runner === undefined) return null;
            return (
              <div className={own.details}>
                {name === LOCAL_RUNNER ? (
                  <span className={own.path}>
                    {project.repo_path ? (
                      <code>{project.repo_path}</code>
                    ) : (
                      "Enter the Repository path above"
                    )}
                  </span>
                ) : (
                  <AutosaveInput
                    className={styles.input}
                    label={`Repository path on ${name}`}
                    placeholder="/Users/me/src/project"
                    value={runner.repo_path}
                    save={async (path) => {
                      await save.mutateAsync(input(names, { [name]: path }));
                    }}
                  />
                )}
                <span className={own.facts}>
                  <span>{runnerStatusText(runner)}</span>
                  {name !== LOCAL_RUNNER && <PathCheck runner={runner} />}
                </span>
              </div>
            );
          }}
        </RunnerOrderList>
      )}
      {save.error !== null && (
        <p role="alert" className={own.error}>
          {errorMessage(save.error)}
        </p>
      )}
      {adding !== null ? (
        <AddPath
          name={adding}
          busy={save.isPending}
          onAdd={(path) =>
            save.mutate(input([...names, adding], { [adding]: path }), {
              onSuccess: () => setAdding(null),
            })
          }
          onCancel={() => {
            save.reset();
            setAdding(null);
          }}
        />
      ) : (
        rest.length > 0 && (
          <Select
            aria-label="Add a runner to this project"
            className={own.add}
            value=""
            placeholder="Add a runner…"
            disabled={save.isPending}
            onChange={(name) => {
              if (name === LOCAL_RUNNER) save.mutate(input([...names, name]));
              else setAdding(name);
            }}
            options={rest.map((runner) => ({
              value: runner.name,
              label: runnerLabel(runner.name),
              description: runnerStatusText(runner),
            }))}
          />
        )
      )}
      <span className={styles.hint}>
        Clone a repository that exists already on the machine yourself and add its path here. Create
        repository in the Project section makes a new one.{" "}
        <Link to="/preferences" hash="runners">
          Register a runner in Preferences
        </Link>
      </span>
    </section>
  );
}
