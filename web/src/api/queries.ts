import { queryOptions, useQueries, useQuery } from "@tanstack/react-query";
import { api, expectData } from "./client";
import type { components } from "./schema";
import type { PaseoProvider } from "./types";

type Schemas = components["schemas"];

export const queryKeys = {
  projects: ["projects"] as const,
  project: (prefix: string) => ["projects", prefix] as const,
  statuses: (prefix: string) => ["projects", prefix, "statuses"] as const,
  types: (prefix: string) => ["projects", prefix, "types"] as const,
  milestones: (prefix: string) => ["projects", prefix, "milestones"] as const,
  // Matches every cached list of a project, whatever its filter.
  tasksPrefix: (prefix: string) => ["tasks", prefix] as const,
  tasks: (prefix: string, q: string, done: boolean) => ["tasks", prefix, { q, done }] as const,
  task: (id: string) => ["task", id] as const,
  search: (q: string) => ["search", q] as const,
  refineStatus: ["refine-status"] as const,
  settings: ["settings"] as const,
  paseoStatus: ["paseo-status"] as const,
  paseoProviders: ["paseo-providers"] as const,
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
  return useQuery(projectsQueryOptions);
}

type Lookups = {
  statuses: Schemas["Status"][] | undefined;
  types: Schemas["TaskType"][] | undefined;
  milestones: Schemas["MilestoneSummary"][] | undefined;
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
    ],
    combine: ([statuses, types, milestones]) => ({
      statuses: statuses.data,
      types: types.data,
      milestones: milestones.data,
      isPending: statuses.isPending || types.isPending || milestones.isPending,
      error: statuses.error ?? types.error ?? milestones.error,
    }),
  });
}

export function useTasks(prefix: string, q: string, done: boolean) {
  return useQuery({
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
      return items;
    },
    // Agents write during the day; polling while the tab is visible keeps the
    // list current without a push channel.
    refetchInterval: taskListRefreshMs,
    refetchIntervalInBackground: false,
    refetchOnWindowFocus: true,
  });
}

export function taskQueryOptions(id: string) {
  return queryOptions({
    queryKey: queryKeys.task(id),
    queryFn: async ({ signal }) =>
      expectData(await api.GET("/api/v1/tasks/{id}", { params: { path: { id } }, signal })),
  });
}

export function useTask(id: string) {
  return useQuery({
    ...taskQueryOptions(id),
    // A refinement finishes on the server without any request from here, so
    // the detail follows it until it is done.
    refetchInterval: (query) =>
      query.state.data?.refinements?.some((run) => run.state === "running") ? refinePollMs : false,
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

export function useSettings() {
  return useQuery({
    queryKey: queryKeys.settings,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/settings", { signal })),
  });
}

export function usePaseoStatus() {
  return useQuery({
    queryKey: queryKeys.paseoStatus,
    queryFn: async ({ signal }) => expectData(await api.GET("/api/v1/paseo/status", { signal })),
    staleTime: 60_000,
  });
}

// Asking Paseo for its providers spawns the CLI, so the dialog enables this
// only while it is open.
export function usePaseoProviders(enabled: boolean) {
  return useQuery({
    queryKey: queryKeys.paseoProviders,
    queryFn: async ({ signal }) =>
      (expectData(await api.GET("/api/v1/paseo/providers", { signal })) as
        PaseoProvider[] | null) ?? [],
    enabled,
    staleTime: 60_000,
  });
}
