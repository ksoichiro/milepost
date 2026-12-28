import { useNavigate } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import {
  queryKeys,
  taskQueryOptions,
  useAgentStatus,
  useProjects,
  useRunningFinish,
} from "../../api/queries";
import type { AgentSession, AgentStatus, Project, StatusCategory } from "../../api/types";
import { toast } from "../../components/Toast";
import { useOnline } from "../../lib/online";
import { confirmStart } from "./startability";
import { StartAgentDialog } from "./StartAgentDialog";
import { repoPathText } from "../../lib/repoPath";

type StartableTask = {
  display_id: string;
  title: string;
  body: string | null;
  status_category: StatusCategory;
};

// The reason the header shows disabled rather than hiding the button.
export const AGENT_BUSY = "An agent is already working on this task";

export const FINISH_RUNNING = "A finish is running on this task";
export const PROJECT_LOADING = "Loading the project";
export const START_RUNNING = "An agent session is still starting";

// The states the server rejects a second start for with 409.
const busyStates: ReadonlyArray<AgentSession["state"]> = [
  "starting",
  "running",
  "requires_action",
  "idle",
];

// Why an agent cannot be started right now, or null. Finished tasks are
// allowed: a follow-up (docs PR, related tasks)
// can start fresh after a finish. While the status loads nothing blocks; the
// server refuses an unavailable start anyway.
export function agentStartBlockReason(
  status: AgentStatus | undefined,
  project: Project,
  online: boolean,
  sessions: ReadonlyArray<Pick<AgentSession, "state">> = [],
  finishRunning = false,
): string | null {
  if (!online) return "You are offline";
  if (status?.available === false) return status.reason;
  if (repoPathText(project) === "") return "Set the repository path in project settings";
  if (finishRunning) return FINISH_RUNNING;
  if (sessions.some((session) => busyStates.includes(session.state))) return AGENT_BUSY;
  return null;
}

// Shared by the detail (button and Shift+A) and the list (Shift+A): one place
// decides whether an agent can be started and owns the dialog.
export function useAgentStart(prefix: string, task: StartableTask | undefined) {
  const status = useAgentStatus();
  const projects = useProjects();
  const online = useOnline();
  const navigate = useNavigate();
  const qc = useQueryClient();
  // The dialog keeps the task it was opened for, so moving the list selection
  // while it is open does not retarget it.
  const [target, setTarget] = useState<Omit<StartableTask, "status_category"> | null>(null);

  // The list rows carry only a badge state that cannot tell stopped from idle,
  // so the task's sessions come from its detail (shared with the detail pane).
  const sessions =
    useQuery({
      ...taskQueryOptions(task?.display_id ?? ""),
      enabled: task !== undefined,
    }).data?.agent_sessions ?? [];

  const finishRunning = useRunningFinish(task?.display_id ?? "");

  const project = projects.data?.find((candidate) => candidate.prefix === prefix);
  // Until the project arrives its repo_path is unknown, and a click would do
  // nothing. A failed lookup is not "loading" and stays silent as before.
  const reason = !task
    ? null
    : project
      ? agentStartBlockReason(status.data, project, online, sessions, finishRunning)
      : projects.isPending
        ? PROJECT_LOADING
        : null;

  function request() {
    if (!task) return;
    if (!project) {
      if (reason !== null) toast.info(reason);
      return;
    }
    if (reason !== null) {
      toast.info(reason);
      return;
    }
    if (!confirmStart(task)) return;
    setTarget({ display_id: task.display_id, title: task.title, body: task.body });
  }

  async function started(session: AgentSession) {
    const id = target?.display_id;
    setTarget(null);
    if (id === undefined) return;
    // A task without sessions has no tabs, and the detail drops ?tab=agent
    // for it. Load the task with its new session before asking for the tab.
    await qc.refetchQueries({ queryKey: queryKeys.task(id) });
    await navigate({
      to: "/p/$prefix/tasks/$id",
      params: { prefix, id },
      search: (previous: Record<string, unknown>) => ({
        ...previous,
        tab: "agent",
        session: session.id,
      }),
    });
  }

  const repoPath = project ? repoPathText(project) : "";
  const dialog: ReactNode =
    target && project && repoPath !== "" ? (
      <StartAgentDialog
        task={{ ...target, prefix }}
        repoPath={repoPath}
        launchTemplate={project.launch_template}
        refineLanguage={project.refine_language}
        workKinds={project.work_kinds ?? []}
        onClose={() => setTarget(null)}
        onStarted={(session) => void started(session)}
      />
    ) : null;

  return { reason, request, dialog };
}
