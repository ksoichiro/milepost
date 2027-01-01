import * as Dialog from "@radix-ui/react-dialog";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useState } from "react";
import { DialogContent } from "../../components/DialogContent";
import {
  errorMessage,
  useCancelRunnerJob,
  useCreateProjectRepository,
  useUpdateProject,
} from "../../api/mutations";
import { queryKeys, useRefineStatus, useWorkKinds } from "../../api/queries";
import type { Project } from "../../api/types";
import { AutosaveInput } from "../../components/AutosaveInput";
import { Select } from "../../components/Select";
import { forgetProject } from "../../lib/lastVisited";
import { renderSampleLaunchText } from "../../lib/launchText";
import { useLaunchDefaults } from "../../lib/useLaunchDefaults";
import { RunnerWaitNotice } from "../runners/RunnerWaitNotice";
import styles from "./SettingsScreen.module.css";
import { repoPathText } from "../../lib/repoPath";

const prefixPattern = /^[A-Z][A-Z0-9]{1,9}$/;

function parseLocalFiles(text: string): string[] {
  return text
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line !== "");
}

type Confirm = "prefix" | "archive" | null;

// How a sort reads the links of a task, from the server's [sort] config.
function sortReadHint(
  status: { sort_read_tools?: string[] | null; sort_codex_read?: boolean } | undefined,
) {
  const tools = status?.sort_read_tools ?? [];
  const claude =
    tools.length > 0
      ? `With Claude Code, links are read with only these tools: ${tools.join(", ")}.`
      : "With Claude Code, links are not read: list the tools in [sort] read_tools in config.toml.";
  const codex = status?.sort_codex_read
    ? "With Codex, links are read with your whole Codex configuration ([sort] codex_read), which trusts all its MCP servers and network access."
    : "With Codex, links are read only when [sort] codex_read is on, which trusts your whole Codex configuration.";
  return `${claude} ${codex}`;
}

export function ProjectSection({ project }: { project: Project }) {
  const update = useUpdateProject(project.prefix);
  const hasRepository = repoPathText(project) !== "";
  // Autosave reports its own failures (see useAutosave).
  const autosave = useUpdateProject(project.prefix, { quiet: true });
  const refineStatus = useRefineStatus();
  const launch = useLaunchDefaults(project);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const [prefixDraft, setPrefixDraft] = useState(project.prefix);
  const [confirm, setConfirm] = useState<Confirm>(null);
  const newPrefix = prefixDraft.trim().toUpperCase();
  const prefixChanged = newPrefix !== project.prefix;
  // The server refuses the pair "local-merge" and "github_ci", so each select
  // disables the choice that would make it.
  const localMerge = (project.integration ?? "pr") === "local-merge";
  const usesGitHubCI = project.auto_merge_check_source === "github_ci";

  async function apply(patch: { prefix: string } | { archived: true }) {
    try {
      await update.mutateAsync(patch);
      // The project routes validate against the cached list, which still holds
      // the old prefix (or the archived project) until it is refetched.
      await queryClient.refetchQueries({ queryKey: queryKeys.projects });
      if ("prefix" in patch) {
        await navigate({ to: "/p/$prefix/settings", params: { prefix: patch.prefix } });
      } else {
        // "/" would otherwise send the user straight back to this project.
        forgetProject();
        await navigate({ to: "/" });
      }
    } catch {
      // Reported by the mutation.
    } finally {
      setConfirm(null);
    }
  }

  return (
    <section className={styles.section} aria-labelledby="project-heading">
      <h2 id="project-heading" className={styles.sectionHeading}>
        Project
      </h2>
      <span className={styles.hint}>
        Text fields save by themselves a moment after you stop typing, and checkboxes save as soon
        as you change them. Changing the prefix and archiving ask you to confirm.
      </span>
      <div className={styles.field}>
        <span>Name</span>
        <AutosaveInput
          className={styles.input}
          label="Project name"
          value={project.name}
          required
          save={(name) => autosave.mutateAsync({ name }).then(() => {})}
        />
      </div>
      <div className={styles.field}>
        <span>Description</span>
        <AutosaveInput
          className={styles.input}
          label="Project description"
          value={project.description}
          multiline
          save={(description) => autosave.mutateAsync({ description }).then(() => {})}
        />
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            checked={project.inbox ?? false}
            // The server refuses the flag on a project with a repository. A
            // project that already has it stays enabled so it can be cleared.
            disabled={update.isPending || (!!project.repo_path && !project.inbox)}
            onChange={(changed) => update.mutate({ inbox: changed.target.checked })}
          />
          Use as inbox
        </label>
        <small className={styles.hint}>
          {project.repo_path && !project.inbox
            ? "Clear the repository path first: the inbox has no repository."
            : "The inbox is listed first and is where Add to inbox puts tasks whose project is not decided yet. Only one project is the inbox: turning this on clears it on the other."}
        </small>
      </div>
      {project.inbox && (
        <div className={styles.field}>
          <label className={styles.inline}>
            <input
              type="checkbox"
              checked={project.inbox_auto_sort ?? true}
              disabled={update.isPending}
              onChange={(changed) => update.mutate({ inbox_auto_sort: changed.target.checked })}
            />
            Sort automatically
          </label>
          <small className={styles.hint}>
            Sort a task on its own once it has not been edited for a while (
            <code>[sort] delay</code> in config.toml, one minute by default). Off, only the Sort
            button runs a sort.
          </small>
          <label className={styles.inline}>
            <input
              type="checkbox"
              checked={project.inbox_auto_move ?? true}
              disabled={update.isPending}
              onChange={(changed) => update.mutate({ inbox_auto_move: changed.target.checked })}
            />
            Move automatically
          </label>
          <small className={styles.hint}>
            When a sort picks a project, move the task there. Off, the pick is only offered as a
            button on the task. {sortReadHint(refineStatus.data)}
          </small>
        </div>
      )}
      {project.inbox ? (
        <div className={styles.field}>
          <span>Local repository path</span>
          <small className={styles.hint}>
            The inbox has no repository. Agents work in the project a task is moved to.
          </small>
        </div>
      ) : (
        <div className={styles.field}>
          <span>Local repository path</span>
          <AutosaveInput
            className={styles.input}
            label="Local repository path"
            value={project.repo_path ?? ""}
            save={(repo_path) => autosave.mutateAsync({ repo_path }).then(() => {})}
          />
          {project.repo_path ? (
            project.repo_managed && (
              <small className={styles.hint}>
                {project.repo_clone_url
                  ? `milepost cloned this repository from ${project.repo_clone_url} and clones it again if the directory goes missing.`
                  : "milepost created this repository. It has no remote and milepost never pushes it, so back the directory up yourself."}
              </small>
            )
          ) : hasRepository ? (
            <small className={styles.hint}>
              This server has no copy. The repository is on the machines under Runners.
            </small>
          ) : (
            <CreateRepository project={project} />
          )}
        </div>
      )}
      <div className={styles.field}>
        <span>Language</span>
        <AutosaveInput
          className={styles.input}
          label="Language"
          placeholder={
            refineStatus.data
              ? `${refineStatus.data.default_language} (default)`
              : "Default from server config"
          }
          value={project.refine_language ?? ""}
          save={(refine_language) => autosave.mutateAsync({ refine_language }).then(() => {})}
        />
      </div>
      <div className={styles.field}>
        <span>Refine instructions</span>
        <AutosaveInput
          className={styles.input}
          label="Refine instructions"
          multiline
          // Servers that predate the setting omit it.
          value={project.refine_instructions ?? ""}
          save={(refine_instructions) =>
            autosave.mutateAsync({ refine_instructions }).then(() => {})
          }
        />
        <small className={styles.hint}>
          Added to the built-in refine prompt for this project's tasks, for example which open
          questions not to ask. Up to 4000 bytes.
        </small>
      </div>
      <WorkKindsField project={project} />
      <div className={styles.field}>
        <span>Launch template</span>
        <AutosaveInput
          className={styles.input}
          label="Launch template"
          multiline
          placeholder={launch.inherited}
          // Servers that predate the setting omit it.
          value={project.launch_template ?? ""}
          save={(launch_template) => autosave.mutateAsync({ launch_template }).then(() => {})}
        />
        <small className={styles.hint}>
          Placeholders: {"{id}"}, {"{title}"}, {"{url}"}, {"{language}"} (the language above, else
          the server's). The first prompt of Start agent and of automatic starts for this project's
          tasks. Empty uses the template in Preferences, else the built-in one. Up to 4000 bytes.
        </small>
        {launch.template !== undefined && launch.language !== undefined && (
          <output className={styles.preview} data-testid="launch-preview">
            {renderSampleLaunchText(launch.template, launch.language)}
          </output>
        )}
        <button
          type="button"
          className={styles.button}
          disabled={!project.launch_template || autosave.isPending}
          onClick={() => void autosave.mutateAsync({ launch_template: "" })}
        >
          Reset to default
        </button>
      </div>
      <div className={styles.field}>
        <span>Agent local files</span>
        <AutosaveInput
          className={styles.input}
          label="Agent local files"
          multiline
          // Servers that predate the setting omit it; null means no patterns.
          value={(project.agent_local_files ?? []).join("\n")}
          save={(text) =>
            autosave.mutateAsync({ agent_local_files: parseLocalFiles(text) }).then(() => {})
          }
        />
        <small className={styles.hint}>
          One pattern per line. These files are copied from the repository into each new agent
          worktree. They must be git-ignored.
        </small>
      </div>
      <div className={styles.field}>
        <span>Agent instruction paths</span>
        <AutosaveInput
          className={styles.input}
          label="Agent instruction paths"
          multiline
          // Servers that predate the setting omit it; empty means the default list.
          value={(project.instruction_paths ?? []).join("\n")}
          save={(text) =>
            autosave.mutateAsync({ instruction_paths: parseLocalFiles(text) }).then(() => {})
          }
        />
        <small className={styles.hint}>
          One glob per line, relative to the repository root. Merging a branch or pull request that
          changes one of these files asks you to confirm first. Empty uses the default: CLAUDE.md,
          AGENTS.md, .claude/**, **/SKILL.md, **/hooks/**, .codex/**
        </small>
      </div>
      <div className={styles.field}>
        <label htmlFor="project-integration">Integration</label>
        <Select
          id="project-integration"
          // Servers that predate the setting omit it, and the default is pull requests.
          value={project.integration ?? "pr"}
          disabled={update.isPending}
          onChange={(next) => update.mutate({ integration: next })}
          options={[
            {
              value: "pr",
              label: "Pull requests",
              description: "Finish a task through its pull request",
            },
            {
              value: "local-merge",
              label: "Local merge",
              description: usesGitHubCI
                ? "Not while the automatic merge check source is GitHub CI"
                : "Merge the recorded branch into main in the local repository",
              disabled: usesGitHubCI,
            },
          ]}
        />
        <small className={styles.hint}>
          Local merge finishes a task by merging its recorded branch into main in the local
          repository. milepost never pushes.
        </small>
      </div>
      <div className={styles.field}>
        <label htmlFor="project-merge-method">Merge method</label>
        <Select
          id="project-merge-method"
          // Servers that predate the setting omit it, and empty follows Preferences.
          value={project.merge_method ?? ""}
          disabled={update.isPending}
          onChange={(next) => update.mutate({ merge_method: next })}
          options={[
            { value: "", label: "Use the Preferences default" },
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
        <small className={styles.hint}>
          How Merge and Merge and finish merge pull requests. The local merge integration always
          creates a merge commit.
        </small>
      </div>
      <div className={styles.field}>
        <label htmlFor="project-auto-merge">Automatic merge</label>
        <Select
          id="project-auto-merge"
          // Servers that predate the setting omit it, and the default is off.
          value={project.auto_merge ?? "off"}
          disabled={update.isPending}
          onChange={(next) => update.mutate({ auto_merge: next })}
          options={[
            { value: "off", label: "Off", description: "Nothing merges automatically" },
            {
              value: "docs_tests",
              label: "Documentation and tests only",
              description: "Merges changes that touch only documentation and tests",
            },
            {
              value: "code",
              label: "Code too, after verification",
              description:
                "Also merges code changes when the agent left a passing verification result",
            },
          ]}
        />
        <small className={styles.hint}>
          Takes finished work into main without a click once every gate passes. Code changes also
          need the agent's passing verification result for the current commit.
        </small>
      </div>
      <div className={styles.field}>
        <label htmlFor="project-auto-merge-check-source">Automatic merge check source</label>
        <Select
          id="project-auto-merge-check-source"
          // Servers that predate the setting omit it, and the default is the command.
          value={project.auto_merge_check_source ?? "command"}
          disabled={update.isPending}
          onChange={(next) => update.mutate({ auto_merge_check_source: next })}
          options={[
            {
              value: "command",
              label: "Command run by milepost",
              description: "Runs the check command on the merge result in a throwaway worktree",
            },
            {
              value: "github_ci",
              label: "GitHub CI of the pull request",
              description: localMerge
                ? "Needs the Pull requests integration"
                : "Merges once the pull request's checks have passed",
              disabled: localMerge,
            },
          ]}
        />
        <small className={styles.hint}>
          Where an automatic merge gets the proof that the change works. With GitHub CI nothing runs
          on this machine: every check of the pull request's latest commit must pass, and one that
          has not started or is still running makes the merge wait.
        </small>
      </div>
      <div className={styles.field}>
        <span>Automatic merge check command</span>
        <AutosaveInput
          className={styles.input}
          label="Automatic merge check command"
          value={project.auto_merge_check_command ?? ""}
          save={(text) =>
            autosave.mutateAsync({ auto_merge_check_command: text.trim() }).then(() => {})
          }
        />
        <small className={styles.hint}>
          {usesGitHubCI
            ? "Not used while the check source is GitHub CI."
            : "Run in the branch before an automatic merge, for example make ci && make web-e2e. Empty means only documentation-only changes pass the check."}
        </small>
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            // Servers that predate the setting omit it, and the default is off.
            checked={project.auto_close_merged ?? false}
            disabled={update.isPending}
            onChange={(changed) => update.mutate({ auto_close_merged: changed.target.checked })}
          />
          Close finished tasks automatically
        </label>
        <small className={styles.hint}>
          Moves a task to Done, ends its session and removes its worktree when the work is merged or
          produced nothing to merge, and the agent recorded that nothing is left for you. A code
          change also needs a passing verification result. The Agent tab says why a task stayed
          open.
        </small>
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            // Servers that predate the setting omit it, and the default is on.
            checked={project.merged_review_enabled ?? true}
            disabled={update.isPending}
            onChange={(changed) => update.mutate({ merged_review_enabled: changed.target.checked })}
          />
          Review merges in the Merged view
        </label>
        <small className={styles.hint}>
          Off hides the Merged view and its Unreviewed merges badge. Turn it off for a project that
          commits to main outside milepost, where the merges need no review.
        </small>
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            // Servers that predate the setting omit it, and the default is on.
            checked={project.refine_auto_apply ?? true}
            // Not the quiet autosave: only useAutosave reports its failures,
            // and a one-shot toggle would otherwise snap back silently.
            disabled={update.isPending}
            onChange={(changed) => update.mutate({ refine_auto_apply: changed.target.checked })}
          />
          Apply refine proposals automatically
        </label>
        <small className={styles.hint}>
          Proposals with an objection, or over edits made during the run, still wait for Apply.
        </small>
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            // Servers that predate the setting omit it, and the default is on.
            checked={project.refine_review_to_todo ?? true}
            disabled={update.isPending}
            onChange={(changed) => update.mutate({ refine_review_to_todo: changed.target.checked })}
          />
          Move to Todo when a refinement is marked reviewed
        </label>
        <small className={styles.hint}>
          Mark reviewed on an applied refinement, automatic or manual, moves a Backlog task to the
          first Todo status. Tasks in any other status stay where they are.
        </small>
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            checked={project.refine_auto_start ?? false}
            // The server refuses auto start without a repository, so the box
            // stays off until a path is saved. A project that already has it
            // on stays enabled so it can be turned off.
            disabled={update.isPending || (!hasRepository && !project.refine_auto_start)}
            onChange={(changed) => update.mutate({ refine_auto_start: changed.target.checked })}
          />
          Refine tasks automatically after a quiet period
        </label>
        <small className={styles.hint}>
          {hasRepository
            ? "Backlog tasks never refined before, with no title or body edit for the delay set in Preferences."
            : "Set a repository path first: automatic refine reads the repository."}
        </small>
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            checked={project.agent_auto_start ?? false}
            // Same rule as automatic refine: the server refuses it without a
            // repository, and a project that has it on can still turn it off.
            disabled={update.isPending || (!hasRepository && !project.agent_auto_start)}
            onChange={(changed) => update.mutate({ agent_auto_start: changed.target.checked })}
          />
          Start agents on Todo tasks automatically
        </label>
        <small className={styles.hint}>
          {hasRepository
            ? "The schedule, the number of agents at once and the backend are set in Preferences, under Agent auto start."
            : "Set a repository path first: an agent works in a worktree of the repository."}
        </small>
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            checked={project.agent_auto_start_unblocked ?? false}
            // It extends the setting above, so it can be ticked only with that
            // one on. A project that has it on can still turn it off.
            disabled={
              update.isPending || (!project.agent_auto_start && !project.agent_auto_start_unblocked)
            }
            onChange={(changed) =>
              update.mutate({ agent_auto_start_unblocked: changed.target.checked })
            }
          />
          Also start a task outside the auto start hours when its prerequisite is finished
        </label>
        <small className={styles.hint}>
          When a task that blocks others is closed, the Todo tasks that waited only for it start
          within a minute or as soon as an agent slot is free. Other Todo tasks still wait for the
          hours set in Preferences.
        </small>
      </div>
      <div className={styles.field}>
        <label htmlFor="project-refine-auto-backend">Automatic refine runs on</label>
        <Select
          id="project-refine-auto-backend"
          value={project.refine_auto_backend ?? ""}
          disabled={update.isPending}
          onChange={(next) => update.mutate({ refine_auto_backend: next })}
          options={[
            { value: "", label: "Server default" },
            { value: "claude", label: "Claude Code" },
            { value: "codex", label: "Codex" },
          ]}
        />
        <small className={styles.hint}>
          The CLI automatic refine uses for this project. The server default is refine.backend,
          Claude Code unless configured otherwise.
        </small>
      </div>
      <div className={styles.field}>
        <label className={styles.inline}>
          <input
            type="checkbox"
            role="switch"
            checked={project.refine_analysis_enabled ?? false}
            disabled={update.isPending}
            onChange={(changed) =>
              update.mutate({ refine_analysis_enabled: changed.target.checked })
            }
          />
          Weekly refine analysis
        </label>
        <small className={styles.hint}>
          Once a week, milepost reads the recent refinements and suggests rules for the refine
          prompt. Suggestions take effect only after you approve them on the Refine page.
        </small>
      </div>
      <div className={styles.field}>
        <label htmlFor="project-prefix">Prefix</label>
        <div className={styles.inline}>
          <input
            id="project-prefix"
            className={styles.input}
            value={prefixDraft}
            onChange={(changed) => setPrefixDraft(changed.target.value.toUpperCase())}
          />
          <button
            type="button"
            className={styles.button}
            disabled={!prefixChanged || !prefixPattern.test(newPrefix)}
            onClick={() => setConfirm("prefix")}
          >
            Change prefix
          </button>
        </div>
      </div>
      <div className={styles.field}>
        <div>
          <button
            type="button"
            className={styles.danger}
            disabled={project.inbox}
            onClick={() => setConfirm("archive")}
          >
            Archive project
          </button>
        </div>
        {project.inbox && (
          <small className={styles.hint}>
            Clear "Use as inbox" before archiving: the inbox cannot be archived.
          </small>
        )}
      </div>

      <Dialog.Root open={confirm !== null} onOpenChange={(open) => !open && setConfirm(null)}>
        <Dialog.Portal>
          <Dialog.Overlay className={styles.overlay} />
          <DialogContent className={styles.dialog} role="alertdialog">
            <Dialog.Title className={styles.dialogTitle}>
              {confirm === "archive" ? "Archive project" : "Change prefix"}
            </Dialog.Title>
            <Dialog.Description className={styles.dialogText}>
              {confirm === "archive"
                ? `${project.name} disappears from the project list. Its tasks are kept.`
                : `Existing IDs change: ${project.prefix}-42 becomes ${newPrefix}-42`}
            </Dialog.Description>
            <div className={styles.dialogActions}>
              <Dialog.Close className={styles.button} type="button">
                Cancel
              </Dialog.Close>
              <button
                type="button"
                className={styles.danger}
                disabled={update.isPending}
                onClick={() =>
                  void apply(confirm === "archive" ? { archived: true } : { prefix: newPrefix })
                }
              >
                {confirm === "archive" ? "Archive" : "Change prefix and IDs"}
              </button>
            </div>
          </DialogContent>
        </Dialog.Portal>
      </Dialog.Root>
    </section>
  );
}

// Shown while a project has no repository. Without a URL milepost runs git init
// and switches the project to local merge; with one it clones. The server picks
// the machine. A runner that is offline makes the repository when it is back, so
// the state comes from the project and not from the request.
function CreateRepository({ project }: { project: Project }) {
  const create = useCreateProjectRepository(project.prefix);
  const cancel = useCancelRunnerJob();
  const [url, setUrl] = useState("");
  const asked = project.repo_creation;
  if (asked?.state === "waiting" && asked.wait) {
    return (
      <RunnerWaitNotice
        what="Create repository"
        wait={asked.wait}
        canceling={cancel.isPending}
        onCancel={() => cancel.mutate(asked.job_id)}
      />
    );
  }
  if (asked?.state === "running") {
    return (
      <small className={styles.hint} role="status">
        Creating the repository on {asked.runner}…
      </small>
    );
  }
  const failure = create.error ? errorMessage(create.error) : asked?.error;
  return (
    <>
      <div className={styles.inline}>
        <input
          className={styles.input}
          aria-label="Remote URL"
          placeholder="Remote URL to clone (optional)"
          value={url}
          disabled={create.isPending}
          onChange={(changed) => setUrl(changed.target.value)}
        />
        <button
          type="button"
          className={styles.button}
          disabled={create.isPending}
          onClick={() => create.mutate({ url: url.trim() || undefined })}
        >
          {create.isPending ? "Creating…" : "Create repository"}
        </button>
      </div>
      {failure && !create.isPending && (
        <small className={styles.hint} role="alert">
          {failure}
        </small>
      )}
      <small className={styles.hint}>
        Or let milepost make one in its repos directory, on the first machine of Default runners
        that is online, or on this server when there are none. Without a URL it creates an empty git
        repository for notes and results and switches the project to local merge. With an https://,
        ssh:// or user@host:path URL it clones the repository.
      </small>
    </>
  );
}

// The server-wide work kinds this project uses. Checking one lets refine pick
// its label and adds its instructions for tasks with that label.
function WorkKindsField({ project }: { project: Project }) {
  const kinds = useWorkKinds();
  const update = useUpdateProject(project.prefix);
  // Servers that predate the setting omit it.
  const used = project.work_kinds ?? [];
  const defined = kinds.data?.work_kinds ?? [];

  function toggle(name: string, on: boolean) {
    // Kept in the order the owner checked them: the instructions follow it.
    const next = on ? [...used, name] : used.filter((n) => n.toLowerCase() !== name.toLowerCase());
    update.mutate({ work_kinds: next });
  }

  return (
    <fieldset className={styles.field} aria-label="Work kinds">
      <legend>Work kinds</legend>
      {defined.length === 0 ? (
        <small className={styles.hint}>
          {kinds.isPending ? "Loading work kinds…" : "No work kinds yet. Add them in Preferences."}
        </small>
      ) : (
        defined.map((kind) => (
          <label key={kind.id} className={styles.inline}>
            <input
              type="checkbox"
              checked={used.some((n) => n.toLowerCase() === kind.name.toLowerCase())}
              disabled={update.isPending}
              onChange={(changed) => toggle(kind.name, changed.target.checked)}
            />
            {kind.name}
            {kind.description !== "" && <small className={styles.hint}> {kind.description}</small>}
          </label>
        ))
      )}
      <small className={styles.hint}>
        Refine can pick these labels for this project's tasks and follows their refine instructions.
        Start agent and automatic starts add their agent instructions after the Launch template for
        tasks with the label. The kinds are defined in Preferences.
      </small>
    </fieldset>
  );
}
