import * as Dialog from "@radix-ui/react-dialog";
import { useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { useQueries, useQuery } from "@tanstack/react-query";
import { errorMessage, useStartAgent, useUploadPendingImage } from "../../api/mutations";
import { taskQueryOptions, useAgentRateLimit, useSettings, useWorkKinds } from "../../api/queries";
import type { AgentSession, AgentStartInput } from "../../api/types";
import {
  appendWorkKindInstructions,
  renderLaunchText,
  taskUrl,
  workKindInstructions,
} from "../../lib/launchText";
import { Select } from "../../components/Select";
import { useLaunchDefaults } from "../../lib/useLaunchDefaults";
import { getPreferences, setPreferences } from "../../lib/preferences";
import { useViewport } from "../../lib/useViewport";
import { findBlanks } from "../refine/blanks";
import styles from "./StartDialog.module.css";
import { AttachButton, AttachmentErrors, AttachmentList } from "./Attachments";
import { useImageAttachments } from "./useImageAttachments";
import { limitResetsAt, resetLabel } from "./usage";
import {
  BACKENDS,
  BACKEND_CHOICES,
  backendLabel,
  choiceLabel,
  effectiveAgentBackend,
  effectiveAgentDefaults,
  effectiveCodexDefaults,
  pickAgentChoices,
  resolveAgentChoices,
  resolveBackend,
  type AgentChoices,
  type Backend,
} from "./choices";
import { ButtonIcon } from "../../components/ButtonIcon";
import { Play } from "lucide-react";

type Props = {
  // Only what the dialog shows and the launch text needs, so a list row works.
  task: { display_id: string; title: string; body: string | null; prefix: string };
  repoPath: string;
  // The project's Launch template and refine language; empty or missing means
  // the server's.
  launchTemplate?: string;
  refineLanguage?: string | null;
  // The names of the work kinds the project uses; missing means none.
  workKinds?: ReadonlyArray<string>;
  onClose(): void;
  onStarted(session: AgentSession): void;
};

// What a Codex mode lets the agent do, from how it maps onto the sandbox and
// approval policy. Claude's modes carry no description: the code does not
// define them beyond their names.
const MODE_DESCRIPTIONS: Record<string, string> = {
  "workspace-write": "Edits files in the workspace sandbox, asks before anything else",
  "read-only": "Reads only, asks before changing anything",
  "auto-review": "Like workspace-write, with approvals reviewed automatically",
  "full-access": "No sandbox and no approval prompts",
};

export function StartAgentDialog({
  task,
  repoPath,
  launchTemplate,
  refineLanguage,
  workKinds = [],
  onClose,
  onStarted,
}: Props) {
  const phone = useViewport() === "phone";
  const start = useStartAgent();
  const upload = useUploadPendingImage(task.prefix);
  const attached = useImageAttachments((file) => upload.mutateAsync(file));
  const launch = useLaunchDefaults({
    launch_template: launchTemplate,
    refine_language: refineLanguage,
  });
  // null until the owner types, so the text follows the template when the
  // settings arrive after the dialog opened. Until then it is empty and Start
  // is disabled.
  const [editedPrompt, setPrompt] = useState<string | null>(null);
  const detail = useQuery(taskQueryOptions(task.display_id)).data;
  const kinds = useWorkKinds();
  // The work kinds' instructions need the task's labels and the definitions.
  // Without kinds in the project neither is waited for; a failed definitions
  // request leaves the text without them rather than blocking Start.
  const kindText =
    workKinds.length === 0
      ? ""
      : detail !== undefined && (kinds.data !== undefined || kinds.isError)
        ? workKindInstructions(
            kinds.data?.work_kinds ?? [],
            workKinds,
            (detail.labels ?? []).map((label) => label.name),
          )
        : undefined;
  const prompt =
    editedPrompt ??
    (launch.template !== undefined && launch.language !== undefined && kindText !== undefined
      ? appendWorkKindInstructions(
          renderLaunchText(
            launch.template,
            task,
            taskUrl(task.prefix, task.display_id),
            launch.language,
          ),
          kindText,
        )
      : "");
  const [saved] = useState(() => getPreferences());
  const settings = useSettings();
  const backendDefault = settings.data ? effectiveAgentBackend(settings.data) : null;
  // Each backend has its own defaults, since its choices differ.
  const claudeDefaults = settings.data ? effectiveAgentDefaults(settings.data) : null;
  const codexDefaults = settings.data ? effectiveCodexDefaults(settings.data) : null;
  // null until the owner changes a select, so the fields follow the settings
  // when they arrive after the dialog opened (design: agent defaults 4.5).
  const [editedBackend, setEditedBackend] = useState<Backend | null>(null);
  const backend =
    editedBackend ?? resolveBackend(saved.agentBackend, saved.agentBackendDefault, backendDefault);
  const [edited, setEdited] = useState<Record<Backend, AgentChoices | null>>({
    claude: null,
    codex: null,
  });
  const defaults = backend === "codex" ? codexDefaults : claudeDefaults;
  const options = BACKEND_CHOICES[backend];
  const choices =
    edited[backend] ??
    (backend === "codex"
      ? resolveAgentChoices(
          pickAgentChoices(
            {
              model: saved.agentCodexModel,
              effort: saved.agentCodexEffort,
              mode: saved.agentCodexMode,
            },
            "codex",
          ),
          saved.agentCodexChoiceDefaults,
          codexDefaults,
          "codex",
        )
      : resolveAgentChoices(
          pickAgentChoices({
            model: saved.agentModel,
            effort: saved.agentEffort,
            mode: saved.agentMode,
          }),
          saved.agentChoiceDefaults,
          claudeDefaults,
        ));
  function edit(next: AgentChoices) {
    setEdited({ ...edited, [backend]: next });
  }
  // Branches of the tasks that block this one: a new session may start from
  // one of them instead of the default branch. The newest branch of an open
  // prerequisite is preselected, which is what auto start does. Only
  // prerequisites in this task's project count: a branch of another
  // repository can be no base.
  const prerequisites = useQueries({
    queries: (detail?.related ?? [])
      .filter((other) => other.kind === "blocked_by")
      .map((other) => taskQueryOptions(other.display_id)),
  });
  const baseOptions = prerequisites.flatMap((query) =>
    query.data && query.data.project_id === detail?.project_id
      ? (query.data.branches ?? []).map((branch) => ({
          value: branch.branch,
          label: `${branch.branch} (${query.data.display_id})`,
          open: query.data.status_category !== "done" && query.data.status_category !== "canceled",
        }))
      : [],
  );
  const [editedBase, setEditedBase] = useState<string | null>(null);
  const baseBranch = editedBase ?? baseOptions.filter((option) => option.open).at(-1)?.value ?? "";
  const [error, setError] = useState<string | null>(null);

  const pending = start.isPending;
  const contentRef = useRef<HTMLDivElement>(null);
  // The focused control is disabled while pending, which drops focus to the
  // body and lets list shortcuts act behind the dialog. Parking focus on the
  // dialog keeps them suppressed.
  useEffect(() => {
    if (pending) contentRef.current?.focus();
  }, [pending]);
  const canStart = prompt.trim() !== "" && !pending && !attached.uploading && !attached.failed;

  function submit() {
    if (!canStart) return;
    // Empty values are left out so the CLI uses its own defaults. The backend
    // is left out for Claude Code, which is what a request without one means.
    const input: AgentStartInput = {
      prompt,
      ...(attached.imageIds.length > 0 && { image_ids: attached.imageIds }),
      ...(backend === "codex" && { backend }),
      ...(choices.model !== "" && { model: choices.model }),
      ...(choices.effort !== "" && { effort: choices.effort }),
      permission_mode: choices.mode,
      ...(baseBranch !== "" && { base_branch: baseBranch }),
    };
    // Only the chosen backend's fields are written; the other one keeps what
    // this device remembered for it.
    setPreferences({
      agentBackend: backend,
      // Without settings the defaults are unknown; keep the recorded ones.
      ...(backendDefault !== null && { agentBackendDefault: backendDefault }),
      ...(backend === "codex"
        ? {
            agentCodexModel: choices.model || null,
            agentCodexEffort: choices.effort || null,
            agentCodexMode: choices.mode,
            ...(defaults !== null && { agentCodexChoiceDefaults: defaults }),
          }
        : {
            agentModel: choices.model || null,
            agentEffort: choices.effort || null,
            agentMode: choices.mode,
            ...(defaults !== null && { agentChoiceDefaults: defaults }),
          }),
    });
    setError(null);
    start.mutate(
      { taskId: task.display_id, input },
      {
        onSuccess: (accepted) => onStarted(accepted.session),
        onError: (failure) => setError(errorMessage(failure)),
      },
    );
  }

  function onSubmit(formEvent: FormEvent<HTMLFormElement>) {
    formEvent.preventDefault();
    submit();
  }

  function onKeyDown(event: KeyboardEvent<HTMLFormElement>) {
    if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
      event.preventDefault();
      submit();
    }
  }

  // A warning only: the owner may start on purpose to have the agent
  // work the questions out.
  // Suggestions only: the owner may start on a full backend on purpose, and
  // nothing here changes the Backend select.
  const claudeLimit = useAgentRateLimit("claude").data;
  const codexLimit = useAgentRateLimit("codex").data;
  const now = new Date();
  const resets: Record<Backend, Date | null> = {
    claude: limitResetsAt(claudeLimit, now),
    codex: limitResetsAt(codexLimit, now),
  };
  const limitNotice = limitMessage(backend, resets, now);

  const openQuestions = findBlanks(task.body ?? "").length;

  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        // Closing mid-start would drop the outcome and invite a second start.
        if (!open && !pending) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className={styles.overlay} />
        <Dialog.Content
          ref={contentRef}
          className={phone ? styles.sheet : styles.dialog}
          aria-describedby={undefined}
        >
          <Dialog.Title className={styles.title}>Start {task.display_id} agent</Dialog.Title>
          <p className={styles.repo}>
            <code>{repoPath}</code> (new worktree)
          </p>
          <form
            className={styles.form}
            onSubmit={onSubmit}
            onKeyDown={onKeyDown}
            onDragOver={attached.onDragOver}
            onDrop={attached.onDrop}
          >
            <label className={styles.field}>
              Prompt
              <textarea
                className={styles.control}
                rows={4}
                value={prompt}
                disabled={pending}
                onChange={(changeEvent) => setPrompt(changeEvent.target.value)}
                onPaste={attached.onPaste}
              />
            </label>
            <AttachmentList attached={attached} />
            <AttachmentErrors attached={attached} />
            <div className={styles.selects}>
              <label className={styles.field}>
                Backend
                <Select
                  className={styles.fill}
                  value={backend}
                  disabled={pending}
                  onChange={(value) => setEditedBackend(value as Backend)}
                  options={BACKENDS.map((value) => ({ value, label: backendLabel(value) }))}
                />
              </label>
              <label className={styles.field}>
                Model
                <Select
                  className={styles.fill}
                  value={choices.model}
                  disabled={pending}
                  onChange={(value) => edit({ ...choices, model: value })}
                  options={options.models.map((value) => ({ value, label: choiceLabel(value) }))}
                />
              </label>
              <label className={styles.field}>
                Effort
                <Select
                  className={styles.fill}
                  value={choices.effort}
                  disabled={pending}
                  onChange={(value) => edit({ ...choices, effort: value })}
                  options={options.efforts.map((value) => ({ value, label: choiceLabel(value) }))}
                />
              </label>
              <label className={styles.field}>
                Mode
                <Select
                  className={styles.fill}
                  value={choices.mode}
                  disabled={pending}
                  onChange={(value) => edit({ ...choices, mode: value })}
                  options={options.modes.map((value) => ({
                    value,
                    label: value,
                    description: MODE_DESCRIPTIONS[value],
                  }))}
                />
              </label>
            </div>
            {baseOptions.length > 0 && (
              <label className={styles.field}>
                Branch from
                <Select
                  className={styles.fill}
                  value={baseBranch}
                  disabled={pending}
                  onChange={setEditedBase}
                  options={[
                    {
                      value: "",
                      label: "Default branch",
                      description: "The project's default branch",
                    },
                    ...baseOptions.map((option) => ({ value: option.value, label: option.label })),
                  ]}
                />
              </label>
            )}
            {limitNotice !== null && (
              <p role="status" className={styles.warning}>
                {limitNotice}
              </p>
            )}
            {openQuestions > 0 && (
              <p className={styles.warning}>
                {openQuestions === 1
                  ? "1 open question remains in the description."
                  : `${openQuestions} open questions remain in the description.`}
              </p>
            )}
            {error !== null && (
              <p role="alert" className={styles.error}>
                {error}
              </p>
            )}
            <div className={styles.actions}>
              <AttachButton
                attached={attached}
                className={`${styles.secondary} ${styles.attach}`}
                disabled={pending}
              />
              <Dialog.Close className={styles.secondary} type="button" disabled={pending}>
                Cancel
              </Dialog.Close>
              <button className={styles.primary} type="submit" disabled={!canStart}>
                {pending ? (
                  <span className={styles.spinner} aria-hidden="true" />
                ) : (
                  <ButtonIcon icon={Play} />
                )}
                Start
              </button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// Says that the chosen backend is at its plan limit and, when another one is
// not, suggests it. When all of them are full it only reports the resets.
function limitMessage(
  backend: Backend,
  resets: Record<Backend, Date | null>,
  now: Date,
): string | null {
  const chosenReset = resets[backend];
  if (chosenReset === null) return null;
  const at = (value: Backend) => `${backendLabel(value)} resets ${resetLabel(resets[value]!, now)}`;
  const others = BACKENDS.filter((value) => value !== backend);
  const free = others.filter((value) => resets[value] === null);
  if (free.length > 0) {
    return `${backendLabel(backend)} has reached its usage limit (${at(backend)}). Consider ${free.map(backendLabel).join(" or ")} instead.`;
  }
  const all = [backend, ...others].map(at).join(", ");
  return `All backends have reached their usage limit (${all}).`;
}
