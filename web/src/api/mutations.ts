import {
  useMutation,
  useQueryClient,
  type QueryClient,
  type QueryKey,
} from "@tanstack/react-query";
import { toast } from "../components/Toast";
import { clock, serverTime } from "../lib/serverClock";
import { setPreferences } from "../lib/preferences";
import { api, ApiError, expectData } from "./client";
import { trackFinishJob } from "./finishJobs";
import { useReportedMutation, whenOnline, type WriteOptions } from "./mutations.tasks";
import { queryKeys, settingsQueryOptions } from "./queries";
import type { components } from "./schema";
import type {
  AgentAnswerInput,
  AgentJob,
  AgentStartInput,
  ChatStartInput,
  DiskWorktree,
  MergeMethod,
  ProjectRunnerInput,
  Runner,
} from "./types";

export * from "./mutations.tasks";

type Schemas = components["schemas"];

// Lookups are denormalized into every task row (status_name, milestone_name,
// ...), so changing one also refreshes the lists. No optimistic copy: these
// screens wait for the server.
function settleLookup(key: (prefix: string) => readonly unknown[]) {
  return (qc: QueryClient, prefix: string) => {
    void qc.invalidateQueries({ queryKey: key(prefix) });
    void qc.invalidateQueries({ queryKey: queryKeys.tasksPrefix(prefix) });
    void qc.invalidateQueries({ queryKey: queryKeys.projects });
  };
}

// A delete of an item that tasks still use is answered with 409. The settings
// screen turns that into a "move them where?" question, so no toast for it.
function inUse(error: Error, variables: { replaceWith?: string }): boolean {
  return error instanceof ApiError && error.status === 409 && variables.replaceWith === undefined;
}

function invalidateProjects(qc: QueryClient) {
  void qc.invalidateQueries({ queryKey: queryKeys.projects });
}

export function useUpdateProject(prefix: string, opts: WriteOptions = {}) {
  return useReportedMutation(
    async (patch: Schemas["UpdateProjectInput"]) =>
      expectData(
        await api.PATCH("/api/v1/projects/{prefix}", { params: { path: { prefix } }, body: patch }),
      ),
    invalidateProjects,
    undefined,
    opts,
  );
}

function invalidateAnalyses(qc: QueryClient, prefix: string) {
  void qc.invalidateQueries({ queryKey: queryKeys.refineAnalyses(prefix) });
  // The pending suggestion count of the rail badge comes with the project list,
  // which sits at exactly this key (the prefixed keys below it are other data).
  void qc.invalidateQueries({ queryKey: queryKeys.projects, exact: true });
}

// git's message (bad URL, no access, directory exists) is shown next to the
// form, where the owner fixes the URL, so it is not toasted.
export function useCreateProjectRepository(prefix: string) {
  return useReportedMutation(
    async (input: Schemas["CreateRepositoryInput"]) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/repository", {
          params: { path: { prefix } },
          body: input,
        }),
      ),
    invalidateProjects,
    () => true,
  );
}

// The screen shows a refusal (already running, out of range, refine
// unavailable) next to the form, so none of them is toasted.
export function useStartRefineAnalysis(prefix: string) {
  return useReportedMutation(
    async (input: Schemas["CreateRefineAnalysisInput"]) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/refine-analyses", {
          params: { path: { prefix } },
          body: input,
        }),
      ),
    (qc) => invalidateAnalyses(qc, prefix),
    () => true,
  );
}

export function useUpdateRefineSuggestion(prefix: string) {
  return useReportedMutation(
    async ({ id, patch }: { id: string; patch: Schemas["UpdateRefineSuggestionInput"] }) =>
      expectData(
        await api.PATCH("/api/v1/refine-suggestions/{id}", {
          params: { path: { id } },
          body: patch,
        }),
      ),
    (qc) => invalidateAnalyses(qc, prefix),
  );
}

export function useCreateProject() {
  return useReportedMutation(
    async (input: Schemas["CreateProjectInput"]) =>
      expectData(await api.POST("/api/v1/projects", { body: input })),
    invalidateProjects,
  );
}

// Milestones

export function useCreateMilestone(prefix: string) {
  const settle = settleLookup(queryKeys.milestones);
  return useReportedMutation(
    async (input: Schemas["CreateMilestoneInput"]) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/milestones", {
          params: { path: { prefix } },
          body: input,
        }),
      ),
    (qc) => settle(qc, prefix),
  );
}

export function useUpdateMilestone(prefix: string, opts: WriteOptions = {}) {
  const settle = settleLookup(queryKeys.milestones);
  return useReportedMutation(
    async ({ id, patch }: { id: string; patch: Schemas["UpdateMilestoneInput"] }) =>
      expectData(
        await api.PATCH("/api/v1/milestones/{id}", { params: { path: { id } }, body: patch }),
      ),
    (qc) => settle(qc, prefix),
    undefined,
    opts,
  );
}

export function useMoveMilestone(prefix: string) {
  const settle = settleLookup(queryKeys.milestones);
  return useReportedMutation(
    async ({ id, move }: { id: string; move: Schemas["MoveInput"] }) =>
      expectData(
        await api.POST("/api/v1/milestones/{id}/move", { params: { path: { id } }, body: move }),
      ),
    (qc) => settle(qc, prefix),
  );
}

export function useDeleteMilestone(prefix: string) {
  const settle = settleLookup(queryKeys.milestones);
  return useReportedMutation(
    async (id: string) => {
      await api.DELETE("/api/v1/milestones/{id}", { params: { path: { id } } });
    },
    (qc) => settle(qc, prefix),
  );
}

// Labels
//
// Task rows carry their labels (id, name, color), so every label write also
// refreshes the lists and the open task detail through settleLookup and the
// detail invalidation below.

function settleLabel(qc: QueryClient, prefix: string) {
  settleLookup(queryKeys.labels)(qc, prefix);
  void qc.invalidateQueries({ queryKey: queryKeys.taskAll });
}

export function useCreateLabel(prefix: string) {
  return useReportedMutation(
    async (input: Schemas["CreateLabelInput"]) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/labels", {
          params: { path: { prefix } },
          body: input,
        }),
      ),
    (qc) => settleLabel(qc, prefix),
  );
}

export function useUpdateLabel(prefix: string, opts: WriteOptions = {}) {
  return useReportedMutation(
    async ({ id, patch }: { id: string; patch: Schemas["UpdateLabelInput"] }) =>
      expectData(await api.PATCH("/api/v1/labels/{id}", { params: { path: { id } }, body: patch })),
    (qc) => settleLabel(qc, prefix),
    undefined,
    opts,
  );
}

export function useDeleteLabel(prefix: string) {
  return useReportedMutation(
    async (id: string) => {
      await api.DELETE("/api/v1/labels/{id}", { params: { path: { id } } });
    },
    (qc) => settleLabel(qc, prefix),
  );
}

// Schedules
//
// A schedule's template is a task, so deleting a schedule also drops that task
// from the lists and any open detail. Creating one adds a template the lists
// hide, so they are left alone.

export function useCreateSchedule(prefix: string) {
  return useReportedMutation(
    async (input: Schemas["CreateScheduleInput"]) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/schedules", {
          params: { path: { prefix } },
          body: input,
        }),
      ),
    (qc) => void qc.invalidateQueries({ queryKey: queryKeys.schedules(prefix) }),
  );
}

export function useUpdateSchedule(prefix: string) {
  return useReportedMutation(
    async ({ id, patch }: { id: string; patch: Schemas["UpdateScheduleInput"] }) =>
      expectData(
        await api.PATCH("/api/v1/schedules/{id}", { params: { path: { id } }, body: patch }),
      ),
    (qc) => void qc.invalidateQueries({ queryKey: queryKeys.schedules(prefix) }),
  );
}

export function useDeleteSchedule(prefix: string) {
  return useReportedMutation(
    async (id: string) => {
      await api.DELETE("/api/v1/schedules/{id}", { params: { path: { id } } });
    },
    (qc) => {
      void qc.invalidateQueries({ queryKey: queryKeys.schedules(prefix) });
      void qc.invalidateQueries({ queryKey: queryKeys.tasksPrefix(prefix) });
      void qc.invalidateQueries({ queryKey: queryKeys.taskAll });
      void qc.invalidateQueries({ queryKey: queryKeys.projects });
    },
  );
}

// Work kinds
//
// A rename or delete rewrites the projects' work_kinds, so projects refresh too.

function settleWorkKinds(qc: QueryClient) {
  void qc.invalidateQueries({ queryKey: queryKeys.workKinds });
  invalidateProjects(qc);
}

export function useCreateWorkKind() {
  return useReportedMutation(
    async (input: Schemas["CreateWorkKindInput"]) =>
      expectData(await api.POST("/api/v1/work-kinds", { body: input })),
    settleWorkKinds,
  );
}

export function useUpdateWorkKind(opts: WriteOptions = {}) {
  return useReportedMutation(
    async ({ id, patch }: { id: string; patch: Schemas["UpdateWorkKindInput"] }) =>
      expectData(
        await api.PATCH("/api/v1/work-kinds/{id}", { params: { path: { id } }, body: patch }),
      ),
    settleWorkKinds,
    undefined,
    opts,
  );
}

export function useDeleteWorkKind() {
  return useReportedMutation(async (id: string) => {
    await api.DELETE("/api/v1/work-kinds/{id}", { params: { path: { id } } });
  }, settleWorkKinds);
}

// Saved filters

function settleSavedFilters(qc: QueryClient) {
  void qc.invalidateQueries({ queryKey: queryKeys.savedFilters });
}

export function useCreateSavedFilter() {
  return useReportedMutation(
    async (input: Schemas["CreateSavedFilterInput"]) =>
      expectData(await api.POST("/api/v1/saved-filters", { body: input })),
    (qc, input) => {
      settleSavedFilters(qc);
      // Saving an AI search marks it saved.
      if (input.search_id)
        void qc.invalidateQueries({ queryKey: queryKeys.aiSearch(input.search_id) });
    },
  );
}

// Starts an AI search of the project. A refusal (refine unavailable) is
// toasted like any write.
export function useStartAISearch(prefix: string) {
  const qc = useQueryClient();
  return useReportedMutation(
    async (input: Schemas["StartAISearchInput"]) => {
      const search = expectData(
        await api.POST("/api/v1/projects/{prefix}/ai-searches", {
          params: { path: { prefix } },
          body: input,
        }),
      );
      // The page shows it at once instead of waiting for the first poll.
      qc.setQueryData(queryKeys.aiSearch(search.id), search);
      return search;
    },
    () => {},
  );
}

export function useUpdateSavedFilter(opts: WriteOptions = {}) {
  return useReportedMutation(
    async ({ id, patch }: { id: string; patch: Schemas["UpdateSavedFilterInput"] }) =>
      expectData(
        await api.PATCH("/api/v1/saved-filters/{id}", { params: { path: { id } }, body: patch }),
      ),
    settleSavedFilters,
    undefined,
    opts,
  );
}

export function useDeleteSavedFilter() {
  return useReportedMutation(async (id: string) => {
    await api.DELETE("/api/v1/saved-filters/{id}", { params: { path: { id } } });
  }, settleSavedFilters);
}

// Statuses

export function useCreateStatus(prefix: string) {
  const settle = settleLookup(queryKeys.statuses);
  return useReportedMutation(
    async (input: Schemas["CreateStatusInput"]) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/statuses", {
          params: { path: { prefix } },
          body: input,
        }),
      ),
    (qc) => settle(qc, prefix),
  );
}

export function useUpdateStatus(prefix: string, opts: WriteOptions = {}) {
  const settle = settleLookup(queryKeys.statuses);
  return useReportedMutation(
    async ({ id, patch }: { id: string; patch: Schemas["UpdateStatusInput"] }) =>
      expectData(
        await api.PATCH("/api/v1/statuses/{id}", { params: { path: { id } }, body: patch }),
      ),
    (qc) => settle(qc, prefix),
    undefined,
    opts,
  );
}

export function useDeleteStatus(prefix: string) {
  const settle = settleLookup(queryKeys.statuses);
  return useReportedMutation(
    async ({ id, replaceWith }: { id: string; replaceWith?: string }) => {
      await api.DELETE("/api/v1/statuses/{id}", {
        params: {
          path: { id },
          ...(replaceWith !== undefined && { query: { replace_with: replaceWith } }),
        },
      });
    },
    (qc) => settle(qc, prefix),
    inUse,
  );
}

export function useMoveStatus(prefix: string) {
  const settle = settleLookup(queryKeys.statuses);
  return useReportedMutation(
    async ({ id, move }: { id: string; move: Schemas["MoveInput"] }) =>
      expectData(
        await api.POST("/api/v1/statuses/{id}/move", { params: { path: { id } }, body: move }),
      ),
    (qc) => settle(qc, prefix),
  );
}

// Task types

export function useCreateType(prefix: string) {
  const settle = settleLookup(queryKeys.types);
  return useReportedMutation(
    async (input: Schemas["CreateTypeInput"]) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/task-types", {
          params: { path: { prefix } },
          body: input,
        }),
      ),
    (qc) => settle(qc, prefix),
  );
}

export function useUpdateType(prefix: string, opts: WriteOptions = {}) {
  const settle = settleLookup(queryKeys.types);
  return useReportedMutation(
    async ({ id, patch }: { id: string; patch: Schemas["UpdateTypeInput"] }) =>
      expectData(
        await api.PATCH("/api/v1/task-types/{id}", { params: { path: { id } }, body: patch }),
      ),
    (qc) => settle(qc, prefix),
    undefined,
    opts,
  );
}

export function useDeleteType(prefix: string) {
  const settle = settleLookup(queryKeys.types);
  return useReportedMutation(
    async ({ id, replaceWith }: { id: string; replaceWith?: string }) => {
      await api.DELETE("/api/v1/task-types/{id}", {
        params: {
          path: { id },
          ...(replaceWith !== undefined && { query: { replace_with: replaceWith } }),
        },
      });
    },
    (qc) => settle(qc, prefix),
    inUse,
  );
}

export function useMoveType(prefix: string) {
  const settle = settleLookup(queryKeys.types);
  return useReportedMutation(
    async ({ id, move }: { id: string; move: Schemas["MoveInput"] }) =>
      expectData(
        await api.POST("/api/v1/task-types/{id}/move", { params: { path: { id } }, body: move }),
      ),
    (qc) => settle(qc, prefix),
  );
}

// A plain mutation: the Preferences section shows the failure under the field
// (a rejected model name is the common case), so no toast reports it.
export function useUpdateSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: whenOnline(async (body: Omit<Schemas["UpdateSettingsInput"], "$schema">) =>
      expectData(await api.PATCH("/api/v1/settings", { body })),
    ),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.settings });
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
    },
  });
}

// Not queued offline: an update is a decision made against what the dialog
// showed, so it is sent now or not at all.
export function useRequestUpdate() {
  const qc = useQueryClient();
  return useMutation({
    // The middleware throws ApiError for a non-2xx answer; the 202 has no body.
    mutationFn: whenOnline(async (sha: string) => {
      await api.POST("/api/v1/updater/requests", { body: { sha } });
    }),
    onSettled: () => void qc.invalidateQueries({ queryKey: queryKeys.updater }),
  });
}

// Looks for a newer published build and changes nothing. Online only, like the
// update.
export function useCheckUpdates() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: whenOnline(async () => expectData(await api.POST("/api/v1/updater/check"))),
    onSuccess: () => void qc.invalidateQueries({ queryKey: queryKeys.updater }),
  });
}

// A plain mutation like the settings one: the Preferences section reports the
// failure in place. The server switches Refine and agent sessions to what it
// finds, so their status is refreshed too.
export function useDetectBinaries() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => expectData(await api.POST("/api/v1/binaries/detect")),
    onSuccess: (data) => {
      qc.setQueryData(queryKeys.binaries, data);
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
      void qc.invalidateQueries({ queryKey: queryKeys.agentStatus });
    },
  });
}

export type UsageTarget = { runnerId: string; backend: "claude" | "codex" };

// Asks the server to read the plan usage from the CLIs themselves, for backends
// with no session running. Claude spends a little usage on a one-line prompt.
// Each answer replaces the cached value that useAgentRateLimit shows as it
// comes, and a target that fails reports to onFailed without holding up the
// others.
export function useRefreshAgentRateLimits(onFailed: (target: UsageTarget, reason: string) => void) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (targets: UsageTarget[]) => {
      await Promise.all(
        targets.map(async (target) => {
          try {
            const data = expectData(
              await api.POST("/api/v1/agent-sessions/rate-limit/refresh", {
                params: { query: { backend: target.backend, runner_id: target.runnerId } },
              }),
            );
            qc.setQueryData(queryKeys.agentRateLimitOf(target.runnerId, target.backend), data);
          } catch (error) {
            onFailed(target, error instanceof Error ? error.message : String(error));
          }
        }),
      );
    },
  });
}

// The manual on/off of agent auto start. Plain mutations like the settings
// one: the Preferences section and the palette dialog show a refusal in place,
// and the palette's clear command toasts it. Successes are toasted here.
function refreshSettings(qc: QueryClient) {
  void qc.invalidateQueries({ queryKey: queryKeys.settings });
}

export function useSetAutoStartOverride() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: Omit<Schemas["SetAutoStartOverrideInput"], "$schema">) =>
      expectData(await api.PUT("/api/v1/agent-auto-start/override", { body })),
    onSuccess: async (override, { hours }) => {
      setPreferences({ autoStartOverrideHours: hours });
      refreshSettings(qc);
      // Confirms the click where the user is, which may not be Preferences
      // (the command palette), so the settings may not be cached yet. Their
      // offset puts the end time in the server's zone like the status text.
      const offset = await qc
        .ensureQueryData(settingsQueryOptions)
        .then((settings) => settings.agent_auto_start_status.utc_offset_minutes)
        .catch(() => undefined);
      const until =
        offset === undefined ? "" : ` until ${clock(serverTime(override.until, offset))}`;
      toast.info(`Agent auto start is ${override.mode}${until}`);
    },
  });
}

export function useClearAutoStartOverride() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => {
      await api.DELETE("/api/v1/agent-auto-start/override");
    },
    onSuccess: () => {
      refreshSettings(qc);
      toast.info("Manual auto start setting cleared");
    },
  });
}

// Agent sessions

// Starting, messaging and finishing all change what the task rows and the
// detail show (agent_state, status), so the task and the session are
// refreshed together. The list key is the bare "tasks" prefix because the
// session mutations know no project.
function settleAgent(qc: QueryClient, taskId: string | undefined, sessionId: string | undefined) {
  if (taskId !== undefined) void qc.invalidateQueries({ queryKey: queryKeys.task(taskId) });
  else void qc.invalidateQueries({ queryKey: queryKeys.taskAll });
  if (sessionId !== undefined) {
    void qc.invalidateQueries({ queryKey: queryKeys.agentSession(sessionId) });
  }
  void qc.invalidateQueries({ queryKey: queryKeys.tasksAll });
}

export function useStartAgent() {
  return useReportedMutation(
    async ({ taskId, input }: { taskId: string; input: AgentStartInput }) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/agent-sessions", {
          params: { path: { id: taskId } },
          body: input,
        }),
      ),
    (qc, { taskId }) => {
      settleAgent(qc, taskId, undefined);
      // The start job runs on the server: let the watch see it running.
      void qc.invalidateQueries({ queryKey: queryKeys.agentJobs(taskId) });
    },
    // The dialog shows the failure and must not offer a second start.
    () => true,
  );
}

export function useSendAgentMessage(sessionId: string) {
  return useReportedMutation(
    async ({ text, imageIds }: { text: string; imageIds: string[] }) => {
      await api.POST("/api/v1/agent-sessions/{sid}/messages", {
        params: { path: { sid: sessionId } },
        body: imageIds.length > 0 ? { text, image_ids: imageIds } : { text },
      });
    },
    (qc) => settleAgent(qc, undefined, sessionId),
    // The message box shows the failure next to the text it keeps.
    () => true,
  );
}

// Runs a shell command ("!" in the message box) in the session's worktree. The
// output arrives as a host/shell event on the stream.
export function useRunAgentShell(sessionId: string) {
  return useReportedMutation(
    async (command: string) => {
      await api.POST("/api/v1/agent-sessions/{sid}/shell", {
        params: { path: { sid: sessionId } },
        body: { command },
      });
    },
    (qc) => settleAgent(qc, undefined, sessionId),
    // The message box shows the failure next to the text it keeps.
    () => true,
  );
}

// Replaces the owner's last message and redoes the conversation from there.
export function useRewindAgentSession(sessionId: string) {
  return useReportedMutation(
    async ({ text, restoreFiles }: { text: string; restoreFiles: boolean }) => {
      await api.POST("/api/v1/agent-sessions/{sid}/rewind", {
        params: { path: { sid: sessionId } },
        body: { text, restore_files: restoreFiles },
      });
    },
    (qc) => settleAgent(qc, undefined, sessionId),
    // The edit form shows the failure next to the text it keeps.
    () => true,
  );
}

// Uploads one image for a later message. Not reported as a toast: the message
// box shows the failure on the thumbnail that failed.
export function useUploadAgentImage(sessionId: string) {
  return useReportedMutation(
    async (file: File) =>
      expectData(
        await api.POST("/api/v1/agent-sessions/{sid}/images", {
          params: { path: { sid: sessionId } },
          // The generated type says string; the body is the raw bytes, so the
          // default JSON serializer is bypassed.
          body: file as unknown as string,
          bodySerializer: (body) => body as unknown as BodyInit,
          headers: { "Content-Type": file.type || "application/octet-stream" },
        }),
      ),
    () => {},
    () => true,
  );
}

// Uploads one image for the first prompt of a chat or an agent session that
// does not exist yet. Reported by the thumbnail that failed, like the above.
export function useUploadPendingImage(prefix: string) {
  return useReportedMutation(
    async (file: File) =>
      expectData(
        await api.POST("/api/v1/projects/{prefix}/chat-images", {
          params: { path: { prefix } },
          body: file as unknown as string,
          bodySerializer: (body) => body as unknown as BodyInit,
          headers: { "Content-Type": file.type || "application/octet-stream" },
        }),
      ),
    () => {},
    () => true,
  );
}

export function useAnswerAgent(sessionId: string) {
  return useReportedMutation(
    async (answer: AgentAnswerInput) => {
      await api.POST("/api/v1/agent-sessions/{sid}/answers", {
        params: { path: { sid: sessionId } },
        body: answer,
      });
    },
    (qc) => {
      settleAgent(qc, undefined, sessionId);
      // Answers clear Needs you immediately, without waiting for the rail's poll.
      void qc.invalidateQueries({ queryKey: queryKeys.agentAttention });
      // The session may be a task chat, a project chat or a help chat.
      void qc.invalidateQueries({
        predicate: ({ queryKey }) => queryKey[0] === "projects" && queryKey[2] === "chats",
      });
      void qc.invalidateQueries({ queryKey: queryKeys.helpChats });
    },
    // Someone else answered first; the card says so and the stream collapses it.
    (error) => error instanceof ApiError && error.status === 409,
  );
}

export function useInterruptAgent(sessionId: string) {
  return useReportedMutation(
    async () => {
      await api.POST("/api/v1/agent-sessions/{sid}/interrupt", {
        params: { path: { sid: sessionId } },
      });
    },
    (qc) => settleAgent(qc, undefined, sessionId),
  );
}

// Restarts an idle session's claude so it reads its settings again. The owner's
// button never waits for a turn: the server answers 409 unless the session is idle.
export function useRestartAgent(sessionId: string) {
  return useReportedMutation(
    async () => {
      await api.POST("/api/v1/agent-sessions/{sid}/restart", {
        params: { path: { sid: sessionId } },
        body: { after_turn: false },
      });
    },
    (qc) => settleAgent(qc, undefined, sessionId),
  );
}

export function useCancelAgentResume(sessionId: string) {
  return useReportedMutation(
    async () => {
      await api.DELETE("/api/v1/agent-sessions/{sid}/auto-resume", {
        params: { path: { sid: sessionId } },
      });
    },
    (qc) => settleAgent(qc, undefined, sessionId),
  );
}

// Project chats

// No prefix means a help chat, which belongs to no project.
type ChatRef = { prefix?: string; sessionId: string };

function chatListKey(prefix: string | undefined): QueryKey {
  return prefix === undefined ? queryKeys.helpChats : queryKeys.projectChats(prefix);
}

function settleChat(qc: QueryClient, prefix: string | undefined, sessionId: string | undefined) {
  void qc.invalidateQueries({ queryKey: chatListKey(prefix) });
  if (sessionId !== undefined) {
    void qc.invalidateQueries({ queryKey: queryKeys.agentSession(sessionId) });
  }
}

export function useStartChat() {
  return useReportedMutation(
    async ({ prefix, input }: { prefix?: string; input: ChatStartInput }) =>
      prefix === undefined
        ? expectData(await api.POST("/api/v1/help-chats", { body: input }))
        : expectData(
            await api.POST("/api/v1/projects/{prefix}/chats", {
              params: { path: { prefix } },
              body: input,
            }),
          ),
    (qc, { prefix }) => settleChat(qc, prefix, undefined),
    // The form shows the failure (a 502 carries why claude did not come up)
    // and keeps the question for another try.
    () => true,
  );
}

export function useRenameChat() {
  return useReportedMutation(
    async ({ sessionId, title }: ChatRef & { title: string }) =>
      expectData(
        await api.PATCH("/api/v1/agent-sessions/{sid}", {
          params: { path: { sid: sessionId } },
          body: { title },
        }),
      ),
    (qc, { prefix, sessionId }) => settleChat(qc, prefix, sessionId),
  );
}

export function useSetChatDone() {
  return useReportedMutation(
    async ({ sessionId, done }: ChatRef & { done: boolean }) =>
      expectData(
        await api.PATCH("/api/v1/agent-sessions/{sid}", {
          params: { path: { sid: sessionId } },
          body: { done },
        }),
      ),
    (qc, { prefix, sessionId }) => {
      settleChat(qc, prefix, sessionId);
      // Done chats leave the Needs you count; without this the Rail badge
      // waits for the next poll.
      void qc.invalidateQueries({ queryKey: queryKeys.agentAttention });
    },
  );
}

// Removing a query that a mounted page still observes makes that page build a
// fresh one on its next render and fetch it, which answers 404 and flashes an
// error before the route changes. So wait until the last observer is gone.
function removeWhenUnobserved(qc: QueryClient, queryKey: QueryKey): void {
  const cache = qc.getQueryCache();
  const watched = () => (cache.find({ queryKey })?.getObserversCount() ?? 0) > 0;
  if (!watched()) {
    qc.removeQueries({ queryKey });
    return;
  }
  const unsubscribe = cache.subscribe(() => {
    if (watched()) return;
    unsubscribe();
    qc.removeQueries({ queryKey });
  });
}

export function useDeleteChat() {
  return useReportedMutation(
    async ({ sessionId }: ChatRef) => {
      await api.DELETE("/api/v1/agent-sessions/{sid}", { params: { path: { sid: sessionId } } });
    },
    (qc, { prefix, sessionId }) => {
      void qc.invalidateQueries({ queryKey: chatListKey(prefix) });
      void qc.invalidateQueries({ queryKey: queryKeys.agentAttention });
      // A refetch would only answer 404; whoever showed the chat moves away.
      removeWhenUnobserved(qc, queryKeys.agentSession(sessionId));
    },
  );
}

export function useFinishTask(taskId: string) {
  const client = useQueryClient();
  return useReportedMutation(
    async (input: {
      merge: string[];
      status?: string;
      merge_method?: MergeMethod;
      confirm_instruction_changes?: boolean;
    }) => {
      const job = expectData(
        await api.POST("/api/v1/tasks/{id}/finish", {
          params: { path: { id: taskId } },
          body: input,
        }),
      );
      // A quick job can end before the refetch below. Seeding it as running
      // lets useFinishJobWatch see it end, and tracking it lets the app-wide
      // alert announce it wherever the owner has gone, so the outcome toast
      // never goes missing.
      trackFinishJob(job.id, taskId);
      client.setQueryData<AgentJob[]>(queryKeys.agentJobs(taskId), (jobs = []) => [
        job,
        ...jobs.filter((other) => other.id !== job.id),
      ]);
      return job;
    },
    (qc) => {
      settleAgent(qc, taskId, undefined);
      void qc.invalidateQueries({ queryKey: queryKeys.finishCandidates(taskId) });
      // The accepted job is running; the poll starts from this refetch.
      void qc.invalidateQueries({ queryKey: queryKeys.agentJobs(taskId) });
      void qc.invalidateQueries({ queryKey: queryKeys.projects });
    },
    // The dialog shows a rejection (candidate or status error) itself.
    () => true,
  );
}

// Merges pull requests only: the sessions and the task status stay, so only
// the task, its pull requests and the finish candidates need a refetch.
export function useMergeTask(taskId: string) {
  return useReportedMutation(
    async (input: {
      merge: string[];
      merge_method?: MergeMethod;
      confirm_instruction_changes?: boolean;
    }) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/merge", {
          params: { path: { id: taskId } },
          body: input,
        }),
      ),
    (qc) => {
      settleAgent(qc, taskId, undefined);
      void qc.invalidateQueries({ queryKey: queryKeys.finishCandidates(taskId) });
    },
    // The dialog shows the failure with the pull requests merged so far.
    () => true,
  );
}

// Fired when a task detail is opened. Failures stay silent: the section keeps
// showing the last known status, and the server never fails on a gh error.
export function useRefreshPullRequests() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) =>
      expectData(
        await api.POST("/api/v1/tasks/{id}/pull-requests/refresh", {
          params: { path: { id } },
        }),
      ),
    onSuccess: (detail, id) => {
      qc.setQueryData(queryKeys.task(id), detail);
      void qc.invalidateQueries({ queryKey: queryKeys.tasksAll });
    },
  });
}

// Merge review marks
//
// The merged list is read from git and takes a moment, so a mark is written
// into the cached lists in place instead of listing again.

type MergedList = Schemas["MergedList"];

function setCachedReview(
  qc: QueryClient,
  prefix: string,
  sha: string,
  review: Schemas["MergedReview"] | undefined,
) {
  qc.setQueriesData<MergedList>({ queryKey: queryKeys.merged(prefix) }, (old) =>
    old
      ? {
          ...old,
          items: (old.items ?? []).map((item) => (item.sha === sha ? { ...item, review } : item)),
        }
      : old,
  );
  // The unreviewed count of the rail badge comes with the project list, which
  // sits at exactly this key (the prefixed keys below it are other data).
  void qc.invalidateQueries({ queryKey: queryKeys.projects, exact: true });
  // The task detail and the branch list show the mark next to the merge.
  void qc.invalidateQueries({ queryKey: queryKeys.taskAll });
  void qc.invalidateQueries({ queryKey: queryKeys.branches(prefix) });
}

export function usePutMergedReview(prefix: string) {
  const qc = useQueryClient();
  return useReportedMutation(
    async ({ sha, verdict, note }: { sha: string; verdict: "ok" | "problem"; note: string }) => {
      const review = expectData(
        await api.PUT("/api/v1/projects/{prefix}/merged/{sha}/review", {
          params: { path: { prefix, sha } },
          body: { verdict, note },
        }),
      );
      setCachedReview(qc, prefix, sha, review);
      return review;
    },
    () => {},
  );
}

export function useDeleteMergedReview(prefix: string) {
  const qc = useQueryClient();
  return useReportedMutation(
    async (sha: string) => {
      await api.DELETE("/api/v1/projects/{prefix}/merged/{sha}/review", {
        params: { path: { prefix, sha } },
      });
      setCachedReview(qc, prefix, sha, undefined);
    },
    () => {},
  );
}

// The request names the machine only for a worktree that is not on the server's.
function worktreeBody({ path, runner_id }: Pick<DiskWorktree, "path" | "runner_id">) {
  return runner_id === "local" ? { path } : { path, runner_id };
}

// Deletes the ignored files of a worktree. The sizes on the disk screen change
// and an idle session turns stopped, so both lists are read again.
export function useCleanWorktree() {
  return useReportedMutation(
    async (row: DiskWorktree) =>
      expectData(await api.POST("/api/v1/worktrees/clean", { body: worktreeBody(row) })),
    (qc) => {
      void qc.invalidateQueries({ queryKey: queryKeys.worktrees });
      void qc.invalidateQueries({ queryKey: queryKeys.agentAttention });
    },
  );
}

// Removes a worktree no session owns, or an empty leftover directory.
export function useRemoveWorktree() {
  return useReportedMutation(
    async (row: DiskWorktree) => {
      await api.POST("/api/v1/worktrees/remove", { body: worktreeBody(row) });
    },
    (qc) => {
      void qc.invalidateQueries({ queryKey: queryKeys.worktrees });
    },
  );
}

function settleRunners(qc: QueryClient) {
  void qc.invalidateQueries({ queryKey: queryKeys.runners });
  void qc.invalidateQueries({ queryKey: queryKeys.runnerJobs });
  void qc.invalidateQueries({ queryKey: queryKeys.runnerDefaults });
  void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
}

export function useCreateRunner() {
  return useReportedMutation(
    async (name: string) => expectData(await api.POST("/api/v1/runners", { body: { name } })),
    settleRunners,
    // The dialog shows the failure next to the name.
    () => true,
  );
}

export function useRenewRunnerCode() {
  return useReportedMutation(
    async (name: string) =>
      expectData(await api.POST("/api/v1/runners/{name}/code", { params: { path: { name } } })),
    settleRunners,
    () => true,
  );
}

export function useSetRunnerEnabled() {
  return useReportedMutation(
    async ({ name, enabled }: { name: string; enabled: boolean }) =>
      expectData(
        await api.PATCH("/api/v1/runners/{name}", {
          params: { path: { name } },
          body: { enabled },
        }),
      ),
    settleRunners,
  );
}

export function useRetryRunnerUpdate() {
  return useReportedMutation(
    async (name: string) =>
      expectData(
        await api.POST("/api/v1/runners/{name}/retry-update", { params: { path: { name } } }),
      ),
    settleRunners,
  );
}

// 0 removes the limit.
export function useSetRunnerLimit() {
  const qc = useQueryClient();
  return useReportedMutation(async ({ name, max }: { name: string; max: number }) => {
    const updated = expectData(
      await api.PATCH("/api/v1/runners/{name}", {
        params: { path: { name } },
        body: { max_sessions: max },
      }),
    );
    // Without this the field shows the old number until the list is read again.
    qc.setQueryData<Runner[]>(queryKeys.runners, (list) =>
      list?.map((runner) =>
        runner.name === name ? { ...runner, max_sessions: updated.max_sessions } : runner,
      ),
    );
    return updated;
  }, settleRunners);
}

export function useRevokeRunner() {
  return useReportedMutation(
    async (name: string) =>
      expectData(await api.POST("/api/v1/runners/{name}/revoke", { params: { path: { name } } })),
    (qc) => {
      settleRunners(qc);
      // It leaves the lists of the projects, and its sessions end.
      invalidateProjects(qc);
    },
    () => true,
  );
}

export function useCancelRunnerJob() {
  return useReportedMutation(
    async (id: string) =>
      expectData(await api.POST("/api/v1/runner-jobs/{id}/cancel", { params: { path: { id } } })),
    (qc) => {
      void qc.invalidateQueries({ queryKey: queryKeys.runnerJobs });
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
      void qc.invalidateQueries({ queryKey: queryKeys.tasksAll });
      // A project shows the repository a runner was asked to make.
      invalidateProjects(qc);
    },
  );
}

export function useSetRunnerDefaults() {
  return useReportedMutation(
    async (runners: string[]) =>
      expectData(await api.PUT("/api/v1/runner-defaults", { body: { runners } })),
    (qc) => {
      void qc.invalidateQueries({ queryKey: queryKeys.runnerDefaults });
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
    },
  );
}

export function useSetProjectRunners(prefix: string) {
  return useReportedMutation(
    async (runners: ProjectRunnerInput[]) =>
      expectData(
        await api.PUT("/api/v1/projects/{prefix}/runners", {
          params: { path: { prefix } },
          body: { runners },
        }),
      ),
    (qc) => {
      // Also refreshes the list itself, which is under the same key.
      invalidateProjects(qc);
      void qc.invalidateQueries({ queryKey: queryKeys.refineStatus });
    },
    // The section shows the failure: it says which rule the list breaks.
    () => true,
  );
}

// Takes back a start that still waits for a runner. The session is removed and
// the task gets its earlier status back.
export function useCancelAgentStart() {
  return useReportedMutation(
    async (sessionId: string) => {
      await api.POST("/api/v1/agent-sessions/{sid}/stop", {
        params: { path: { sid: sessionId } },
      });
    },
    (qc, sessionId) => settleAgent(qc, undefined, sessionId),
  );
}

export function useWithdrawAgentMessage(sessionId: string) {
  return useReportedMutation(
    async (messageId: string) => {
      await api.DELETE("/api/v1/agent-sessions/{sid}/messages/{message}", {
        params: { path: { sid: sessionId, message: messageId } },
      });
    },
    (qc) => void qc.invalidateQueries({ queryKey: queryKeys.agentMessages(sessionId) }),
  );
}
