import { http, HttpResponse } from "msw";
import type { components } from "../api/schema";
import { queryTouchesFinished } from "../api/queries";

type Schemas = components["schemas"];

const createdAt = "2026-10-24T09:00:00.000000000Z";

function project(id: string, prefix: string, name: string, openTaskCount: number) {
  return {
    id,
    prefix,
    name,
    description: "",
    next_task_number: openTaskCount + 1,
    open_task_count: openTaskCount,
    archived_at: null,
    created_at: createdAt,
    updated_at: createdAt,
  } satisfies Schemas["ProjectSummary"];
}

export const projects: Schemas["ProjectSummary"][] = [
  project("01PROJMOD", "MOD", "Minecraft mod", 3),
  project("01PROJFUDA", "FUDA", "fuda", 0),
];

const statusSpecs = [
  ["Backlog", "backlog"],
  ["Todo", "todo"],
  ["In Progress", "in_progress"],
  ["Done", "done"],
  ["Canceled", "canceled"],
] as const;

export const statuses: Schemas["Status"][] = statusSpecs.map(([name, category], index) => ({
  id: `01STATUS${index}`,
  project_id: "01PROJMOD",
  name,
  category,
  rank: `a${index}`,
  is_default: name === "Backlog",
  created_at: createdAt,
  updated_at: createdAt,
}));

export const taskTypes: Schemas["TaskType"][] = ["Goal", "Feature", "Task", "Step"].map(
  (name, index) => ({
    id: `01TYPE${index}`,
    project_id: "01PROJMOD",
    name,
    rank: `a${index}`,
    is_default: name === "Task",
    created_at: createdAt,
    updated_at: createdAt,
  }),
);

export const milestones: Schemas["MilestoneSummary"][] = [];

function task(
  number: number,
  fields: Pick<Schemas["Task"], "title" | "body" | "priority" | "rank"> & {
    status: (typeof statuses)[number];
  },
): Schemas["Task"] {
  const type = taskTypes[2];
  return {
    id: `01TASKMOD${number}`,
    project_id: "01PROJMOD",
    prefix: "MOD",
    number,
    display_id: `MOD-${number}`,
    title: fields.title,
    body: fields.body,
    type_id: type?.id ?? "",
    type_name: type?.name ?? "",
    status_id: fields.status.id,
    status_name: fields.status.name,
    status_category: fields.status.category,
    priority: fields.priority,
    rank: fields.rank,
    parent_id: null,
    parent_display_id: null,
    milestone_id: null,
    milestone_name: null,
    completed_at: fields.status.category === "done" ? createdAt : null,
    created_at: createdAt,
    updated_at: createdAt,
  };
}

function status(name: string): Schemas["Status"] {
  const found = statuses.find((candidate) => candidate.name === name);
  if (!found) throw new Error(`no fixture status ${name}`);
  return found;
}

export const tasks: Schemas["Task"][] = [
  task(1, {
    title: "Add the ore generation config",
    body: "Ore veins should be configurable per biome.",
    priority: "P0",
    rank: "a0",
    status: status("In Progress"),
  }),
  task(2, {
    title: "Fix the crafting recipe for the hammer",
    body: null,
    priority: "P2",
    rank: "a1",
    status: status("Todo"),
  }),
  task(3, {
    title: "Write the changelog for 0.2.0",
    body: "- ore config\n- hammer recipe",
    priority: null,
    rank: "a2",
    status: status("Backlog"),
  }),
  task(4, {
    title: "Port to the new mappings",
    body: "Done in the previous release.",
    priority: "P1",
    rank: "a3",
    status: status("Done"),
  }),
];

const finishedCategories = new Set(["done", "canceled"]);

// A deliberately small stand-in for the server's filter: enough for project
// scoping and for hiding finished tasks the way the store does by default.
function listTasks(q: string): Schemas["Task"][] {
  const prefix = /(?:^|\s)project:(\S+)/.exec(q)?.[1]?.toUpperCase();
  const showFinished = queryTouchesFinished(q);
  return tasks.filter(
    (candidate) =>
      (prefix === undefined || candidate.prefix === prefix) &&
      (showFinished || !finishedCategories.has(candidate.status_category)),
  );
}

function notFound(detail: string) {
  return HttpResponse.json({ title: "Not Found", status: 404, detail }, { status: 404 });
}

function knownProject(prefix: unknown) {
  return projects.some((candidate) => candidate.prefix === String(prefix).toUpperCase());
}

export const handlers = [
  http.get("*/api/v1/projects", () => HttpResponse.json(projects)),
  http.get("*/api/v1/projects/:prefix/statuses", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json(statuses) : notFound("project not found"),
  ),
  http.get("*/api/v1/projects/:prefix/task-types", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json(taskTypes) : notFound("project not found"),
  ),
  http.get("*/api/v1/projects/:prefix/milestones", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json(milestones) : notFound("project not found"),
  ),
  http.get("*/api/v1/tasks", ({ request }) => {
    const q = new URL(request.url).searchParams.get("q") ?? "";
    return HttpResponse.json({ items: listTasks(q), next_cursor: "" });
  }),
];
