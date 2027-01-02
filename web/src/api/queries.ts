import {
  keepPreviousData,
  queryOptions,
  useInfiniteQuery,
  useQueries,
  useQuery,
} from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { ApiError, api, expectData } from "./client";
import { overlayTask, overlayTasks } from "../offline/overlay";
import { useOnline } from "../lib/online";
import type { components } from "./schema";

type Schemas = components["schemas"];

export const queryKeys = {
  worktrees: ["worktrees"] as const,
  projects: ["projects"] as const,
  project: (prefix: string) => ["projects", prefix] as const,
  statuses: (prefix: string) => ["projects", prefix, "statuses"] as const,
  types: (prefix: string) => ["projects", prefix, "types"] as const,
  milestones: (prefix: string) => ["projects", prefix, "milestones"] as const,
  labels: (prefix: string) => ["projects", prefix, "labels"] as const,
  schedules: (prefix: string) => ["projects", prefix, "schedules"] as const,
  cronPreview: (expr: string) => ["cron-preview", expr] as const,
  // Matches every cached list of a project, whatever its filter.
  tasksPrefix: (prefix: string) => ["tasks", prefix] as const,
  // Matches every cached task list of every project.
  tasksAll: ["tasks"] as const,
  tasks: (prefix: string, q: string, done: boolean) => ["tasks", prefix, { q, done }] as const,
  // Matches every cached task detail (and everything keyed under task(id)).
  taskAll: ["task"] as const,
  task: (id: string) => ["task", id] as const,
  // Under task(id), so invalidating a task refreshes its map too.
  descendants: (id: string) => ["task", id, "descendants"] as const,
  search: (q: string) => ["search", q] as const,
  refineStatus: ["refine-status"] as const,
  // Under refineStatus, so what refreshes that refreshes these too.
  projectRefineStatus: (prefix: string) => ["refine-status", prefix] as const,
  relationScan: (id: string) => ["task", id, "relation-scan"] as const,
  branches: (prefix: string) => ["projects", prefix, "branches"] as const,
  branchGraph: (prefix: string, limit: number) =>
    ["projects", prefix, "branch-graph", limit] as const,
  movedOut: (prefix: string) => ["projects", prefix, "moved-out"] as const,
  inboxSorts: (prefix: string) => ["projects", prefix, "inbox-sorts"] as const,
  inboxSort: (id: string) => ["task", id, "inbox-sort"] as const,
  refineAnalyses: (prefix: string) => ["projects", prefix, "refine-analyses"] as const,
  binaries: ["binaries"] as const,
  runners: ["runners"] as const,
  runnerJobs: ["runner-jobs"] as const,
  terminals: ["terminals"] as const,
  runnerDefaults: ["runner-defaults"] as const,
  projectRunners: (prefix: string) => ["projects", prefix, "runners"] as const,
  agentMessages: (id: string) => ["agent-session", id, "messages"] as const,
  settings: ["settings"] as const,
  workKinds: ["work-kinds"] as const,
  savedFilters: ["saved-filters"] as const,
  aiSearch: (id: string) => ["ai-search", id] as const,
  aiSearchStats: (prefix: string, days: number, limit: number) =>
    ["projects", prefix, "ai-search-stats", days, limit] as const,
  serverVersion: ["server-version"] as const,
  updater: ["updater"] as const,
  updaterLog: (name: string) => ["updater", "log", name] as const,
  agentStatus: ["agent-status"] as const,
  agentAttention: ["agent-attention"] as const,
  agentRateLimit: ["agent-rate-limit"] as const,
  agentRateLimitOf: (runnerId: string, backend: string) =>
    ["agent-rate-limit", runnerId, backend] as const,
  agentSession: (id: string) => ["agent-session", id] as const,
  agentChanges: (id: string) => ["agent-session", id, "changes"] as const,
  agentTree: (id: string) => ["agent-session", id, "files"] as const,
  agentFiles: (id: string) => ["agent-session", id, "file"] as const,
  agentFile: (id: string, path: string, digest?: string) =>
    digest === undefined
      ? (["agent-session", id, "file", path] as const)
      : (["agent-session", id, "file", path, digest] as const),
  projectChats: (prefix: string) => ["projects", prefix, "chats"] as const,
  helpChats: ["help-chats"] as const,
  agentJobs: (taskId: string) => ["agent-jobs", taskId] as const,
  // Matches every cached Merged view of a project, whatever its range.
  merged: (prefix: string) => ["projects", prefix, "merged"] as const,
  mergedRange: (prefix: string, from?: string, to?: string, sha?: string) =>
    ["projects", prefix, "merged", from, to, sha] as const,
  preventionDraft: (prefix: string, sha: string, note: string) =>
    ["projects", prefix, "merged", sha, "prevention-draft", note] as const,
  reviewPrompt: (taskId: string, sessionId: string) =>
    ["review-prompt", taskId, sessionId] as const,
  agentJob: (id: string) => ["agent-job", id] as const,
  offlineConflict: (taskId: string, seq: number) => ["offline-conflict", taskId, seq] as const,
  finishCandidates: (taskId: string) => ["task", taskId, "finish-candidates"] as const,
  autoClose: (taskId: string) => ["task", taskId, "auto-close"] as const,
};

// The store hides finished tasks unless the query itself talks about
// categories or openness, so such a query already says what the user wants.
export function queryTouchesFinished(q: string): boolean {
  return /(^|\s)-?(category|open):/.test(q);
}

function taskListQuery(prefix: string, q: string, done: boolean): string {
  const terms = [`project:${prefix}`];
  const userQuery = q.trim();
  if (userQuery !== "") terms.push(userQuery);
  if (done && !queryTouchesFinished(userQuery)) terms.push("open:all");
  return terms.join(" ");
}

const taskPageSize = 200;
const taskListRefreshMs = 30_000;
// An agent's state changes on its own, so rows that show one refresh faster.
const taskListAgentRefreshMs = 10_000;
// A watched pull request is checked every 30 s on the server.
const prWatchRefreshMs = 10_000;
const refinePollMs = 3000;
const refineIdlePollMs = 30_000;

// Go encodes an empty slice as null, which the schema mirrors; lists are
// normalized to arrays here so components never have to tell the two apart.
// Shared with the "/" route loader, which reads the list outside React.
export const projectsQueryOptions = queryOptions({
  queryKey: queryKeys.projects,
  queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/projects", { signal })) ?? [],
});

export function useProjects() {
  return useQuery({
    ...projectsQueryOptions,
    // A runner makes the repository on its own time, and the list tells when.
    refetchInterval: (query) =>
      query.state.data?.some((project) =>
        ["waiting", "running"].includes(project.repo_creation?.state ?? ""),
      )
        ? runnerPollMs
        : false,
  });
}

// The project flagged as the inbox, when there is one. The server lists it
// first, but the flag is what decides.
export function useInbox(): Schemas["ProjectSummary"] | undefined {
  return useProjects().data?.find((project) => project.inbox && project.archived_at === null);
}

// Tasks moved out of the project in the last 7 days, for the inbox's "Sorted
// recently" list.
export function useMovedOut(prefix: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.movedOut(prefix),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/moved-out", {
          params: { path: { prefix }, query: { days: 7 } },
          signal,
        }),
      ) ?? [],
    enabled,
  });
}

// The newest sort of every task of the inbox that has one. A sort finishes
// on the server by itself, so the list is polled only while one runs.
export function useInboxSorts(prefix: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.inboxSorts(prefix),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/inbox-sorts", {
          params: { path: { prefix } },
          signal,
        }),
      ) ?? [],
    enabled,
    refetchInterval: (query) =>
      query.state.data?.some((sort) => sort.state === "running") ? refinePollMs : false,
  });
}

// The newest sort of one task, or null when it was never sorted.
export function useInboxSort(id: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.inboxSort(id),
    queryFn: async ({ signal }) =>
      (expectData(
        await api.GET("/api/v1/tasks/{id}/inbox-sorts", { params: { path: { id } }, signal }),
      ) ?? [])[0] ?? null,
    enabled,
    refetchInterval: (query) => (query.state.data?.state === "running" ? refinePollMs : false),
  });
}

export function useSchedules(prefix: string) {
  return useQuery({
    queryKey: queryKeys.schedules(prefix),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/schedules", {
          params: { path: { prefix } },
          signal,
        }),
      ) ?? [],
  });
}

const cronPreviewDebounceMs = 300;

// The next slots of an expression, asked for once typing pauses. `ready` is
// true only when the answer is for the text now in the field, so a stale
// preview never enables a save. An invalid expression comes back as 422 and
// its message is `error`.
export function useCronPreview(expr: string): {
  next: string[];
  error: string | null;
  ready: boolean;
} {
  const trimmed = expr.trim();
  const [debounced, setDebounced] = useState(trimmed);
  useEffect(() => {
    const timer = setTimeout(() => setDebounced(trimmed), cronPreviewDebounceMs);
    return () => clearTimeout(timer);
  }, [trimmed]);
  const query = useQuery({
    queryKey: queryKeys.cronPreview(debounced),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/cron/preview", { params: { query: { expr: debounced } }, signal }),
      ),
    enabled: debounced !== "",
    retry: false,
    staleTime: 60_000,
  });
  const current = debounced === trimmed && trimmed !== "";
  const error = current && query.error ? errorText(query.error) : null;
  const ready = current && query.data !== undefined && !query.error;
  return { next: ready ? (query.data?.next ?? []) : [], error, ready };
}

function errorText(error: Error): string {
  return error instanceof ApiError ? error.detail : error.message;
}

type Lookups = {
  statuses: Schemas["Status"][] | undefined;
  types: Schemas["TaskType"][] | undefined;
  milestones: Schemas["MilestoneSummary"][] | undefined;
  labels: Schemas["LabelSummary"][] | undefined;
  isPending: boolean;
  error: Error | null;
};

export function useLookups(prefix: string): Lookups {
  const path = { prefix };
  return useQueries({
    queries: [
      {
        queryKey: queryKeys.statuses(prefix),
        queryFn: async ({ signal }) =>
          expectData(
            await api.GET("/api/v1/projects/{prefix}/statuses", { params: { path }, signal }),
          ) ?? [],
      },
      {
        queryKey: queryKeys.types(prefix),
        queryFn: async ({ signal }) =>
          expectData(
            await api.GET("/api/v1/projects/{prefix}/task-types", { params: { path }, signal }),
          ) ?? [],
      },
      {
        queryKey: queryKeys.milestones(prefix),
        queryFn: async ({ signal }) =>
          expectData(
            await api.GET("/api/v1/projects/{prefix}/milestones", { params: { path }, signal }),
          ) ?? [],
      },
      {
        queryKey: queryKeys.labels(prefix),
        queryFn: async ({ signal }) =>
          expectData(
            await api.GET("/api/v1/projects/{prefix}/labels", { params: { path }, signal }),
          ) ?? [],
      },
    ],
    combine: ([statuses, types, milestones, labels]) => ({
      statuses: statuses.data,
      types: types.data,
      milestones: milestones.data,
      labels: labels.data,
      isPending: statuses.isPending || types.isPending || milestones.isPending || labels.isPending,
      error: statuses.error ?? types.error ?? milestones.error ?? labels.error,
    }),
  });
}

export function taskRefetchInterval(tasks: Schemas["Task"][] | undefined): number {
  // A watched pull request changes status on the server without any request
  // from here, so it speeds the poll up like a running agent does.
  if (
    tasks?.some(
      (task) =>
        task.agent_state === "working" ||
        task.agent_state === "needs_you" ||
        (task.agent_state === "your_turn" && task.agent_resume_at != null),
    )
  )
    return taskListAgentRefreshMs;
  if (tasks?.some((task) => (task.pr_badges ?? []).some((pr) => pr.watching))) {
    return prWatchRefreshMs;
  }
  return taskListRefreshMs;
}

export function useTasks(prefix: string, q: string, done: boolean, enabled = true) {
  return useQuery({
    enabled,
    queryKey: queryKeys.tasks(prefix, q, done),
    queryFn: async ({ signal }) => {
      const query = taskListQuery(prefix, q, done);
      const items: Schemas["Task"][] = [];
      let cursor = "";
      // The list view shows a project's whole backlog at once, so every page
      // is fetched rather than paging in the UI.
      do {
        const page = expectData(
          await api.GET("/api/v1/tasks", {
            params: {
              query: { q: query, sort: "rank", limit: taskPageSize, ...(cursor && { cursor }) },
            },
            signal,
          }),
        );
        items.push(...(page.items ?? []));
        cursor = page.next_cursor;
      } while (cursor !== "");
      return overlayTasks(items);
    },
    // Agents write during the day; polling while the tab is visible keeps the
    // list current without a push channel.
    refetchInterval: (query) => taskRefetchInterval(query.state.data),
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
  });
}

// Every task below a task, in any project, depth first: the map of an
// undertaking. Refetched on focus because children change in other projects
// and sessions without touching this task.
export function useDescendants(id: string, enabled = true) {
  return useQuery({
    enabled,
    queryKey: queryKeys.descendants(id),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/tasks/{id}/descendants", { params: { path: { id } }, signal }),
      ),
    refetchOnWindowFocus: true,
  });
}

export function taskQueryOptions(id: string) {
  return queryOptions({
    queryKey: queryKeys.task(id),
    queryFn: async ({ signal }) => {
      return overlayTask(
        expectData(await api.GET("/api/v1/tasks/{id}", { params: { path: { id } }, signal })),
      );
    },
  });
}

export function taskRefetchIntervalFor(task: Schemas["TaskDetail"] | undefined): number | false {
  // A refinement finishes on the server without any request from here, so
  // the detail follows it until it is done. A watched pull request changes
  // status there too.
  if (task?.refinements?.some((run) => run.state === "running")) return refinePollMs;
  if (task?.pull_requests?.some((pr) => pr.watching)) return prWatchRefreshMs;
  return false;
}

export function useTask(id: string, pollInterval?: number) {
  return useQuery({
    ...taskQueryOptions(id),
    refetchInterval: (query) => taskRefetchIntervalFor(query.state.data) || pollInterval || false,
  });
}

export function useSearch(q: string) {
  return useQuery({
    queryKey: queryKeys.search(q),
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/search", { params: { query: { q } }, signal })).hits ?? [],
    enabled: q.length >= 1,
    staleTime: 10_000,
  });
}

// Detected once at server start and again on request, so there is nothing to poll.
export function useBinaries() {
  return useQuery({
    queryKey: queryKeys.binaries,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/binaries", { signal })),
  });
}

// A runner reports every few seconds, and the owner watches the screens that
// show it while a machine is being connected.
const runnerPollMs = 5_000;
const usagePollMs = 60_000;

export function useRunners(enabled = true) {
  return useQuery({
    enabled,
    queryKey: queryKeys.runners,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/runners", { signal })) ?? [],
    refetchInterval: runnerPollMs,
  });
}

// What waits for a runner and what runs on one. The server lists newest first,
// and the oldest is the next to run.
export function useRunnerJobs() {
  return useQuery({
    queryKey: queryKeys.runnerJobs,
    queryFn: async ({ signal }) => {
      const [waiting, running] = await Promise.all(
        (["waiting", "running"] as const).map(async (state) =>
          expectData(
            await api.GET("/api/v1/runner-jobs", { params: { query: { state } }, signal }),
          ),
        ),
      );
      return { waiting: (waiting ?? []).toReversed(), running: (running ?? []).toReversed() };
    },
    refetchInterval: runnerPollMs,
  });
}

export function useRunnerDefaults(poll = false) {
  return useQuery({
    refetchInterval: poll ? usagePollMs : false,
    queryKey: queryKeys.runnerDefaults,
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/runner-defaults", { signal })) ?? [],
  });
}

// The runners a project uses, in order. Empty when it runs on the server.
export function useProjectRunners(prefix: string) {
  return useQuery({
    queryKey: queryKeys.projectRunners(prefix),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/runners", {
          params: { path: { prefix } },
          signal,
        }),
      ) ?? [],
    // A path is checked by its runner after it was saved.
    refetchInterval: (query) => ((query.state.data ?? []).length > 0 ? runnerPollMs : false),
  });
}

// Messages kept for a session whose runner cannot be reached.
export function useAgentMessages(id: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.agentMessages(id),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/agent-sessions/{sid}/messages", {
          params: { path: { sid: id } },
          signal,
        }),
      ).messages,
    enabled,
    refetchInterval: runnerPollMs,
  });
}

// The runner of a session and what the session waits for. The event stream has
// neither, and a runner that goes away says nothing, so a session that is not
// on the server's own machine is asked about while it is open.
export function useSessionRunner(
  session: Pick<Schemas["AgentSession"], "id" | "runner_id" | "state">,
) {
  // A start that waits has no runner yet.
  const remote =
    session.state !== "finished" &&
    (session.runner_id ? session.runner_id !== "local" : session.state === "starting");
  const { data } = useQuery({
    ...agentSessionQueryOptions(session.id),
    enabled: remote,
    refetchInterval: runnerPollMs,
  });
  return remote ? { runner: data?.runner ?? "", wait: data?.runner_wait } : { runner: "" };
}

// The branch overview runs git, so it is read page by page on its own screen
// and is refreshed by visiting again, never polled. The cache is dropped on
// leaving (gcTime 0) and not refetched on focus, because refetching an
// infinite query would run git again for every page loaded so far.
export function useProjectBranches(prefix: string) {
  return useInfiniteQuery({
    queryKey: queryKeys.branches(prefix),
    queryFn: async ({ pageParam, signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/branches", {
          params: { path: { prefix }, query: pageParam === "" ? {} : { cursor: pageParam } },
          signal,
        }),
      ),
    initialPageParam: "",
    getNextPageParam: (last) => (last.next_cursor === "" ? undefined : last.next_cursor),
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

export function useMerged(prefix: string, from?: string, to?: string, sha?: string) {
  return useQuery({
    queryKey: queryKeys.mergedRange(prefix, from, to, sha),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/merged", {
          params: { path: { prefix }, query: { from, to, sha } },
          signal,
        }),
      ),
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

// The draft of a prevention task for a problem found in a merge. It is read
// when the form opens and never cached: the note in it may change between
// openings, and git may have moved.
export function usePreventionDraft(prefix: string, sha: string, note: string) {
  return useQuery({
    queryKey: queryKeys.preventionDraft(prefix, sha, note),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/merged/{sha}/prevention-draft", {
          params: { path: { prefix, sha }, query: { note } },
          signal,
        }),
      ),
    staleTime: 0,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
  });
}

// Like the list, the graph is read fresh on every visit: git changes outside
// milepost, so a cached picture would mislead. A larger limit reads the newer
// commits again (the lanes need all rows), so the rows already on screen stay
// while it loads.
export function useBranchGraph(prefix: string, limit: number) {
  return useQuery({
    queryKey: queryKeys.branchGraph(prefix, limit),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/branches/graph", {
          params: { path: { prefix }, query: { limit } },
          signal,
        }),
      ),
    placeholderData: keepPreviousData,
    staleTime: 0,
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

// A running analysis finishes on the server by itself, so the list is polled
// only while one runs; a run started from another client shows up on the next
// visit or after a write here.
export function useRefineAnalyses(prefix: string) {
  return useQuery({
    queryKey: queryKeys.refineAnalyses(prefix),
    queryFn: async ({ signal }) =>
      (await expectData(
        await api.GET("/api/v1/projects/{prefix}/refine-analyses", {
          params: { path: { prefix } },
          signal,
        }),
      )) ?? [],
    refetchInterval: (query) =>
      query.state.data?.some((analysis) => analysis.state === "running") ? refinePollMs : false,
  });
}

// The newest duplicate and related task scan of a task, or null when it was
// never scanned. It finishes on the server by itself, so it is polled only
// while it runs.
export function useRelationScan(id: string) {
  return useQuery({
    queryKey: queryKeys.relationScan(id),
    queryFn: async ({ signal }) =>
      (expectData(
        await api.GET("/api/v1/tasks/{id}/relation-scans", { params: { path: { id } }, signal }),
      ) ?? [])[0] ?? null,
    refetchInterval: (query) => (query.state.data?.state === "running" ? refinePollMs : false),
  });
}

// An AI search of the Tasks view. It finishes on the server by itself, so it
// is polled only while it runs. A finished search never changes, except for
// its saved flag.
export function useAISearch(id: string | undefined) {
  return useQuery({
    queryKey: queryKeys.aiSearch(id ?? ""),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/ai-searches/{id}", { params: { path: { id: id ?? "" } }, signal }),
      ),
    enabled: id !== undefined && id !== "",
    refetchInterval: (query) => (query.state.data?.state === "running" ? refinePollMs : false),
  });
}

// The summary of a project's recorded AI searches. Searches finish on the
// server and are not watched here: reopening the screen counts again.
export function useAISearchStats(prefix: string, days: number, limit: number) {
  return useQuery({
    queryKey: queryKeys.aiSearchStats(prefix, days, limit),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/ai-search-stats", {
          params: { path: { prefix }, query: { days, limit } },
          signal,
        }),
      ),
    placeholderData: keepPreviousData,
    staleTime: 0,
  });
}

export type AttentionCounts = { tasks: number; chats: number };

// Whether an attention item waits for the owner: approval, question or
// failure, and a chat's answer to read (Your turn), which stays until the
// chat is marked done or answered. A task's Your turn is not counted.
export function waitsForOwner(item: Schemas["AgentAttention"]): boolean {
  return (
    item.badge === "needs_you" ||
    item.badge === "failed" ||
    (item.kind === "chat" && item.badge === "your_turn")
  );
}

// Per project prefix, the sessions that wait for the owner. Failed counts too:
// a failed session also needs a human. A help chat has no project, so it is
// left out of the per project counts and shows in the bell list only.
export function useAttentionCounts(): Map<string, AttentionCounts> {
  const { data } = useQuery({
    queryKey: queryKeys.agentAttention,
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/agent-sessions/attention", { signal })),
    refetchInterval: taskListAgentRefreshMs,
    refetchIntervalInBackground: false,
    select: (body) => {
      const counts = new Map<string, AttentionCounts>();
      for (const item of body.items ?? []) {
        if (!waitsForOwner(item) || item.project_prefix === "") continue;
        const entry = counts.get(item.project_prefix) ?? { tasks: 0, chats: 0 };
        if (item.kind === "chat") entry.chats += 1;
        else entry.tasks += 1;
        counts.set(item.project_prefix, entry);
      }
      return counts;
    },
  });
  return data ?? emptyCounts;
}

const emptyCounts = new Map<string, AttentionCounts>();

// Per project prefix, the sessions that are working right now. Shares the
// query of useAttentionCounts, so it costs no extra request.
export function useWorkingCounts(): Map<string, AttentionCounts> {
  const { data } = useQuery({
    queryKey: queryKeys.agentAttention,
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/agent-sessions/attention", { signal })),
    refetchInterval: taskListAgentRefreshMs,
    refetchIntervalInBackground: false,
    select: (body) => {
      const counts = new Map<string, AttentionCounts>();
      for (const item of body.items ?? []) {
        if (item.badge !== "working") continue;
        const entry = counts.get(item.project_prefix) ?? { tasks: 0, chats: 0 };
        if (item.kind === "chat") entry.chats += 1;
        else entry.tasks += 1;
        counts.set(item.project_prefix, entry);
      }
      return counts;
    },
  });
  return data ?? emptyCounts;
}

// The task sessions that are starting or running, the ones the auto start
// limit counts. A session that waits for the owner idles and costs no CPU, and
// a chat only reads, so neither tells whether another agent fits right now.
export function useWorkingAgents() {
  const { data } = useQuery({
    queryKey: queryKeys.agentAttention,
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/agent-sessions/attention", { signal })),
    refetchInterval: taskListAgentRefreshMs,
    refetchIntervalInBackground: false,
    select: (body) =>
      (body.items ?? []).filter((item) => item.kind === "task" && item.badge === "working"),
  });
  return data ?? emptyWorking;
}

const emptyWorking: Schemas["AgentAttention"][] = [];

// The sessions behind useAttentionCounts, for listing them across projects.
// The same badges count, so the list and the rail's counts agree.
export function useWaitingSessions() {
  const { data } = useQuery({
    queryKey: queryKeys.agentAttention,
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/agent-sessions/attention", { signal })),
    refetchInterval: taskListAgentRefreshMs,
    refetchIntervalInBackground: false,
    select: (body) => (body.items ?? []).filter(waitsForOwner),
  });
  return data ?? emptyWaiting;
}

const emptyWaiting: Schemas["AgentAttention"][] = [];

// Whether a refine of the project can start, and on which backends. Its own
// query because each project follows its own runner list.
export function useProjectRefineStatus(prefix: string) {
  return useQuery({
    queryKey: queryKeys.projectRefineStatus(prefix),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/refine/status", { params: { query: { project: prefix } }, signal }),
      ),
    refetchInterval: refineIdlePollMs,
  });
}

// What runs, and whether the refine models can be checked.
export function useRefineStatus() {
  return useQuery({
    queryKey: queryKeys.refineStatus,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/refine/status", { signal })),
    // Fast while something runs so the indicator and the completion toast
    // follow it, slow otherwise to notice runs started from another client.
    refetchInterval: (query) =>
      query.state.data?.running?.length ? refinePollMs : refineIdlePollMs,
    // A completion notification is for the owner who is in another tab or
    // app, so a hidden tab has to keep noticing runs finish.
    refetchIntervalInBackground: true,
  });
}

// The server keeps only the newest value, so a minute is fresh enough; turn
// ends invalidate it sooner.
// Claude and Codex each have their own plan windows, and each runner its own
// sign-in, so the meters ask for the backend and the runner of the session they
// sit in. An empty runner is one that is not known yet.
export function useAgentRateLimit(backend: "claude" | "codex", runnerId: string) {
  return useQuery({
    enabled: runnerId !== "",
    queryKey: queryKeys.agentRateLimitOf(runnerId, backend),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/agent-sessions/rate-limit", {
          params: { query: { backend, runner_id: runnerId } },
          signal,
        }),
      ),
    refetchInterval: usagePollMs,
  });
}

// The runner whose usage is shown where only one fits: the first online one of
// the default runners, and this server without a list. The server picks the
// same one for the backend it reports (Store.UsageRunner). The ID is empty
// until the list is known.
export function useUsageRunner(): { id: string; name: string } {
  const { data, isPending } = useRunnerDefaults(true);
  const list = (data ?? []).filter((runner) => runner.status !== "revoked");
  const runner = list.find((candidate) => candidate.status === "online") ?? list[0];
  if (runner !== undefined) return { id: runner.runner_id, name: runner.name };
  return { id: isPending ? "" : "local", name: "local" };
}

export const settingsQueryOptions = queryOptions({
  queryKey: queryKeys.settings,
  queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/settings", { signal })),
});

export function useSettings() {
  return useQuery(settingsQueryOptions);
}

// The server-wide work kinds and the built-in presets.
export function useWorkKinds() {
  return useQuery({
    queryKey: queryKeys.workKinds,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/work-kinds", { signal })),
    staleTime: 60_000,
  });
}

// The saved task-list filters, shared by every project.
export function useSavedFilters() {
  return useQuery({
    queryKey: queryKeys.savedFilters,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/saved-filters", { signal })),
    staleTime: 60_000,
  });
}

export function useAgentStatus() {
  return useQuery({
    queryKey: queryKeys.agentStatus,
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/agent-sessions/status", { signal })),
    staleTime: 60_000,
  });
}

export const terminalsQueryOptions = queryOptions({
  queryKey: queryKeys.terminals,
  queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/terminals", { signal })),
  staleTime: 60_000,
});

// Whether the server lets this browser open a terminal: it has a token and runs
// agent sessions. Not while offline, when nothing could be opened.
export function useTerminalsAvailable(): boolean {
  const online = useOnline();
  const { data } = useQuery(terminalsQueryOptions);
  return online && data?.available === true;
}

// The running server's version. It comes from the health endpoint rather than
// a tag in index.html: the service worker serves a precached index.html that a
// Go-only deploy never invalidates, whereas /api/v1/ reads go network-first
// and fall back to the cached value only offline.
export function useServerVersion(): string | null {
  const { data } = useQuery({
    queryKey: queryKeys.serverVersion,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/health", { signal })),
    select: (health) => (health.version === "" ? null : health.version),
    // A server update changes it while the page stays open, and the notice
    // that asks for a reload reads it.
    refetchInterval: 30_000,
  });
  return data ?? null;
}

const updaterRunningPollMs = 2000;
const updaterIdlePollMs = 30_000;

export function updaterFinal(state: string | undefined): boolean {
  return state === undefined || ["idle", "succeeded", "failed", "rolled_back"].includes(state);
}

// Polls fast while an update runs. The server is down for part of it, so a
// failed fetch keeps the last data and the section shows "reconnecting".
export function useUpdater() {
  return useQuery({
    queryKey: queryKeys.updater,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/updater", { signal })),
    // A queued request counts as running: the status stays idle until the
    // updater picks it up, and the page must notice that promptly.
    refetchInterval: (query) =>
      updaterFinal(query.state.data?.status.state) && !query.state.data?.requested
        ? updaterIdlePollMs
        : updaterRunningPollMs,
    refetchIntervalInBackground: true,
    retry: false,
  });
}

export function useUpdaterLog(name: string | null, live: boolean) {
  return useQuery({
    queryKey: queryKeys.updaterLog(name ?? ""),
    enabled: name !== null,
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/updater/logs/{name}", {
          params: { path: { name: name ?? "" } },
          signal,
        }),
      ),
    // Only a running update changes its log.
    refetchInterval: live ? updaterRunningPollMs : false,
  });
}

function agentSessionQueryOptions(id: string) {
  return queryOptions({
    queryKey: queryKeys.agentSession(id),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/agent-sessions/{sid}", { params: { path: { sid: id } }, signal }),
      ),
  });
}

export function useAgentSession(id: string) {
  return useQuery(agentSessionQueryOptions(id));
}

// Asking for the changes runs git in the worktree, so the panel enables this
// only while it is open.
export function useAgentChanges(id: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.agentChanges(id),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/agent-sessions/{sid}/changes", {
          params: { path: { sid: id } },
          signal,
        }),
      ).changes ?? [],
    enabled,
  });
}

// Every file of the worktree, as paths. An error the server explains (a runner
// that is too old for it) is an answer, so it is not retried.
export function useAgentTree(id: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.agentTree(id),
    queryFn: async ({ signal }) => {
      const { files, truncated } = expectData(
        await api.GET("/api/v1/agent-sessions/{sid}/files", {
          params: { path: { sid: id } },
          signal,
        }),
      );
      return { files: files ?? [], truncated: truncated ?? false };
    },
    enabled,
    retry: (count, error) => !(error instanceof ApiError) && count < 2,
  });
}

// The file viewer reads a worktree file. A 404 (the file or the worktree is
// gone) is an answer, not a flake, so it is not retried. With the digest of a
// change the file is read again when the digest differs, and only then; what
// was read before stays on screen meanwhile.
export function useAgentFile(
  id: string,
  path: string,
  { digest, enabled = true }: { digest?: string; enabled?: boolean } = {},
) {
  return useQuery({
    queryKey: queryKeys.agentFile(id, path, digest),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/agent-sessions/{sid}/file", {
          params: { path: { sid: id }, query: { path } },
          signal,
        }),
      ),
    enabled,
    ...(digest !== undefined && { staleTime: Infinity }),
    placeholderData: (previous, query) =>
      query?.queryKey[1] === id && query.queryKey[3] === path ? previous : undefined,
    retry: (count, error) => !(error instanceof ApiError && error.status < 500) && count < 2,
  });
}

// A chat's badge moves on its own while it works or waits for the owner, so
// the list follows it then; otherwise only the owner's actions change it.
export function chatRefetchInterval(chats: Schemas["AgentChat"][] | undefined): number | false {
  return chats?.some((chat) => chat.badge === "working" || chat.badge === "needs_you")
    ? taskListAgentRefreshMs
    : false;
}

// enabled: off where there is no project to ask about (the palette outside one).
export function useProjectChats(prefix: string, enabled = true) {
  return useQuery({
    enabled,
    queryKey: queryKeys.projectChats(prefix),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/chats", { params: { path: { prefix } }, signal }),
      ).items ?? [],
    refetchInterval: (query) => chatRefetchInterval(query.state.data),
    refetchIntervalInBackground: false,
  });
}

// The help chats: questions about milepost itself, which belong to no project.
export function useHelpChats(enabled = true) {
  return useQuery({
    enabled,
    queryKey: queryKeys.helpChats,
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/help-chats", { signal })).items ?? [],
    refetchInterval: (query) => chatRefetchInterval(query.state.data),
    refetchIntervalInBackground: false,
  });
}

// The chat list of a project, or the help chats when there is no prefix.
export function useChatList(prefix: string | undefined) {
  const project = useProjectChats(prefix ?? "", prefix !== undefined);
  const help = useHelpChats(prefix === undefined);
  return prefix === undefined ? help : project;
}

// The chats whose title, task or conversation text contains q, for the list's
// search box. Its key sits under the list's so settleChat refreshes it too.
export function useChatSearch(prefix: string | undefined, q: string) {
  return useQuery({
    enabled: q !== "",
    queryKey: [
      ...(prefix === undefined ? queryKeys.helpChats : queryKeys.projectChats(prefix)),
      "search",
      q,
    ] as const,
    queryFn: async ({ signal }) =>
      prefix === undefined
        ? (expectData(await api.GET("/api/v1/help-chats", { params: { query: { q } }, signal }))
            .items ?? [])
        : (expectData(
            await api.GET("/api/v1/projects/{prefix}/chats", {
              params: { path: { prefix }, query: { q } },
              signal,
            }),
          ).items ?? []),
  });
}

// The chats about one task (a filter on the project's chat list). Its key
// sits under projectChats so settleChat refreshes it with the list.
export function useTaskChats(prefix: string, task: string, enabled = true) {
  return useQuery({
    enabled,
    queryKey: [...queryKeys.projectChats(prefix), "task", task] as const,
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/projects/{prefix}/chats", {
          params: { path: { prefix }, query: { task } },
          signal,
        }),
      ).items ?? [],
    refetchInterval: (query) => chatRefetchInterval(query.state.data),
    refetchIntervalInBackground: false,
  });
}

export const jobPollMs = 2000;

// The background jobs of a task, newest first. Polled while one runs so the
// toolbar and the outcome toast follow it; otherwise read once on load.
export function useAgentJobs(taskId: string) {
  return useQuery({
    queryKey: queryKeys.agentJobs(taskId),
    queryFn: async ({ signal }) =>
      (
        expectData(
          await api.GET("/api/v1/agent-jobs", { params: { query: { task: taskId } }, signal }),
        ).items ?? []
      ).sort((a, b) => b.created_at.localeCompare(a.created_at)),
    enabled: taskId !== "",
    refetchInterval: (query) =>
      query.state.data?.some((job) => job.state === "running") ? jobPollMs : false,
  });
}

export function useRunningFinish(taskId: string): boolean {
  return (
    useAgentJobs(taskId).data?.some((job) => job.kind === "finish" && job.state === "running") ??
    false
  );
}

// Asks GitHub about each pull request, so only the finish dialog enables it.
export function useFinishCandidates(taskId: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.finishCandidates(taskId),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/tasks/{id}/finish-candidates", {
          params: { path: { id: taskId } },
          signal,
        }),
      ).candidates ?? [],
    enabled,
  });
}

// Asks git and GitHub when the project closes finished tasks, so it is only
// enabled while the answer is shown.
export function useAutoClose(taskId: string, enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.autoClose(taskId),
    queryFn: async ({ signal }) =>
      expectData(
        await api.GET("/api/v1/tasks/{id}/auto-close", {
          params: { path: { id: taskId } },
          signal,
        }),
      ),
    enabled,
  });
}

// Reads every worktree's size from the disk, so it is slow and never polled.
export function useWorktrees() {
  return useQuery({
    queryKey: queryKeys.worktrees,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/worktrees", { signal })),
    staleTime: 0,
    refetchOnWindowFocus: false,
  });
}
