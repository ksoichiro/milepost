import { http, HttpResponse } from "msw";
import type { components } from "../api/schema";
import { queryTouchesFinished } from "../api/queries";

type Schemas = components["schemas"];

const createdAt = "2026-10-24T09:00:00.000000000Z";

// The auto start fields every Settings response carries.
export const autoStartFixture = {
  agent_auto_start: {
    app_url: "",
    backend: "",
    effort: "",
    enabled: false,
    fallbacks: [],
    max_working: 1,
    model: "",
    permission_mode: "auto",
    windows: [],
  },
  agent_auto_start_status: {
    backend: "",
    max_working: 1,
    next: null,
    override: null,
    reason: "",
    reserved: 0,
    state: "off",
    time_zone: "UTC",
    until: null,
    utc_offset_minutes: 0,
    working: 0,
  },
} satisfies Pick<Schemas["Settings"], "agent_auto_start" | "agent_auto_start_status">;

function project(id: string, prefix: string, name: string, openTaskCount: number) {
  return {
    id,
    prefix,
    name,
    description: "",
    next_task_number: openTaskCount + 1,
    open_task_count: openTaskCount,
    pending_suggestion_count: 0,
    unreviewed_merged_count: 0,
    archived_at: null,
    repo_path: null,
    refine_language: null,
    refine_auto_apply: true,
    agent_local_files: null,
    created_at: createdAt,
    updated_at: createdAt,
  } satisfies Schemas["ProjectSummary"];
}

export const projects: Schemas["ProjectSummary"][] = [
  project("01PROJMOD", "MOD", "Minecraft mod", 3),
  project("01PROJFUDA", "FUDA", "milepost", 0),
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

function milestone(
  index: number,
  fields: Pick<Schemas["MilestoneSummary"], "name" | "target_date" | "completed_at"> & {
    description?: string;
    open: number;
    done: number;
  },
): Schemas["MilestoneSummary"] {
  return {
    id: `01MILE${index}`,
    project_id: "01PROJMOD",
    name: fields.name,
    description: fields.description ?? "",
    rank: `a${index}`,
    target_date: fields.target_date,
    completed_at: fields.completed_at,
    open_task_count: fields.open,
    done_task_count: fields.done,
    created_at: createdAt,
    updated_at: createdAt,
  };
}

// Empty by default: the task list shows a group for every open milestone, so
// seeding them here would change its grouping tests. The milestones screen
// tests call seedMilestones().
export const milestones: Schemas["MilestoneSummary"][] = [];

function label(
  index: number,
  fields: { name: string; color?: string; description?: string; open?: number; done?: number },
): Schemas["LabelSummary"] {
  return {
    id: `01LABEL${index}`,
    project_id: "01PROJMOD",
    name: fields.name,
    color: fields.color ?? "",
    description: fields.description ?? "",
    open_task_count: fields.open ?? 0,
    done_task_count: fields.done ?? 0,
    created_at: createdAt,
    updated_at: createdAt,
  };
}

// Empty by default, like milestones: tests that need labels call seedLabels().
export const labels: Schemas["LabelSummary"][] = [];
// The server-wide work kinds; empty unless a test adds some.
export const workKinds: Schemas["WorkKind"][] = [];
// The saved task-list filters; empty unless a test adds some.
export const savedFilters: Schemas["SavedFilter"][] = [];
export const workKindPresets: Schemas["WorkKindPreset"][] = [
  {
    name: "review",
    color: "#bc4c00",
    description: "Responds to review comments on an existing pull request",
    refine_instructions: "Keep it to the comments.",
    agent_instructions: "Answer the review comments.",
    skip_auto_start: false,
  },
  {
    name: "decision",
    color: "#8250df",
    description: "Decides something and records it",
    refine_instructions: "Write it as a decision.",
    agent_instructions: "Decide with the owner.",
    skip_auto_start: true,
  },
];

export function workKind(id: number, fields: Partial<Schemas["WorkKind"]>): Schemas["WorkKind"] {
  return {
    id: `wk${id}`,
    name: `kind${id}`,
    color: "",
    description: "",
    refine_instructions: "",
    agent_instructions: "",
    skip_auto_start: false,
    created_at: createdAt,
    updated_at: createdAt,
    ...fields,
  };
}

export function seedLabels(): void {
  labels.splice(
    0,
    labels.length,
    label(0, { name: "bug", color: "#d73a4a", description: "Something is broken", open: 2 }),
    label(1, { name: "needs design", open: 1, done: 3 }),
  );
}

// Empty by default: tests that need schedules call seedSchedules().
export const schedules: Schemas["ScheduleSummary"][] = [];
// Tasks that a schedule created, by display ID, for the "Created by schedule"
// notice of the task detail.
export const scheduleRuns = new Map<string, Schemas["TaskScheduleRun"]>();

export function seedSchedules(): void {
  const at = new Date(Date.now() + 3_600_000).toISOString();
  schedules.splice(0, schedules.length, {
    id: "01SCHED0",
    template: { id: "01TASKMOD90", display_id: "MOD-90", title: "Weekly review {date}" },
    cron: "0 9 * * 1",
    status: null,
    enabled: true,
    skip_if_open: false,
    next_runs: [at],
    last_task: {
      id: "01TASKMOD91",
      display_id: "MOD-91",
      title: "Weekly review 2026-11-09",
      status_category: "todo",
      slot_at: createdAt,
    },
    created_at: createdAt,
    updated_at: createdAt,
  });
}

// The agent fields of Settings, all unset.
export const noAgentDefaults = {
  agent_model: null,
  agent_model_default: null,
  agent_effort: null,
  agent_effort_default: null,
  agent_mode: null,
  agent_mode_default: null,
  agent_backend: null,
  agent_backend_default: null,
  agent_codex_model: null,
  agent_codex_model_default: null,
  agent_codex_effort: null,
  agent_codex_effort_default: null,
  agent_codex_mode: null,
  agent_codex_mode_default: null,
  agent_auto_resume: null,
  agent_auto_resume_default: true,
} satisfies Partial<Schemas["Settings"]>;

// Sorted by rank, the way the server returns them. No task points at these.
const seeded: Schemas["MilestoneSummary"][] = [
  milestone(0, { name: "0.1.0", target_date: null, completed_at: createdAt, open: 0, done: 5 }),
  milestone(1, {
    name: "0.2.0",
    description: "Ore and recipes",
    target_date: "2026-11-01",
    completed_at: null,
    open: 3,
    done: 1,
  }),
  milestone(2, { name: "0.3.0", target_date: null, completed_at: null, open: 0, done: 0 }),
];

export function seedMilestones(): void {
  milestones.splice(0, milestones.length, ...structuredClone(seeded));
}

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
    summary: "",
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
    labels: [],
    completed_at: fields.status.category === "done" ? createdAt : null,
    created_at: createdAt,
    updated_at: createdAt,
    refine_pending: false,
    refine_failed: false,
    agent_state: null,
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

export const comments: Schemas["Comment"][] = [
  {
    id: "01CMT1",
    task_id: "01TASKMOD1",
    body: "Started on the **ore** config.",
    actor: "claude-code",
    created_at: "2026-10-24T10:00:00.000000000Z",
    updated_at: "2026-10-24T10:00:00.000000000Z",
    images: [],
  },
];

export const activity: Schemas["Activity"][] = [
  {
    id: "01ACT1",
    task_id: "01TASKMOD1",
    actor: "owner",
    at: "2026-10-24T09:30:00.000000000Z",
    field: "status",
    old_value: "Todo",
    new_value: "In Progress",
  },
  {
    id: "01ACT2",
    task_id: "01TASKMOD1",
    actor: "owner",
    at: "2026-10-24T10:30:00.000000000Z",
    field: "milestone",
    old_value: null,
    new_value: "0.2.0",
  },
];

// Undirected links between two display IDs.
export const relations: { a: string; b: string; kind: string }[] = [];
// The scan GET /tasks/:id/relation-scans returns; tests push one to set it up.
export const relationScans: Schemas["RelationScan"][] = [];
// AI searches by ID. POST finishes a search at once with aiSearchOutcome
// applied, so a test sets the outcome before it starts the search.
export const aiSearches: Schemas["AISearch"][] = [];
export const aiSearchOutcome: { value: Partial<Schemas["AISearch"]> } = { value: {} };
// Inbox sorts by task ULID; tests push one to set up a row's sort state.
export const inboxSorts: Schemas["InboxSort"][] = [];

export function inboxSortOf(
  taskId: string,
  fields: Partial<Schemas["InboxSort"]> = {},
): Schemas["InboxSort"] {
  return {
    id: `sort-${taskId}-${inboxSorts.length}`,
    task_id: taskId,
    state: "succeeded",
    actor: "owner",
    backend: "claude",
    base_title: "",
    base_body: null,
    read_state: "none",
    decision: "stay",
    project: "",
    candidates: [],
    reason: "",
    proposed_title: "",
    proposed_body: "",
    outcome: "stayed",
    moved_to: "",
    rewritten: false,
    comment_id: null,
    error_kind: "",
    error_detail: "",
    created_at: "2026-01-01T00:00:00Z",
    finished_at: null,
    ...fields,
  };
}

// Writes change the arrays above in place; each test starts from this copy.
const pristineTasks = structuredClone(tasks);
const pristineComments = structuredClone(comments);
const pristineActivity = structuredClone(activity);
const pristineProjects = structuredClone(projects);
const pristineStatuses = structuredClone(statuses);
const pristineTaskTypes = structuredClone(taskTypes);

export function resetFixtures(): void {
  tasks.splice(0, tasks.length, ...structuredClone(pristineTasks));
  comments.splice(0, comments.length, ...structuredClone(pristineComments));
  activity.splice(0, activity.length, ...structuredClone(pristineActivity));
  projects.splice(0, projects.length, ...structuredClone(pristineProjects));
  statuses.splice(0, statuses.length, ...structuredClone(pristineStatuses));
  taskTypes.splice(0, taskTypes.length, ...structuredClone(pristineTaskTypes));
  milestones.length = 0;
  labels.length = 0;
  schedules.length = 0;
  scheduleRuns.clear();
  workKinds.length = 0;
  savedFilters.length = 0;
  relations.length = 0;
  relationScans.length = 0;
  aiSearches.length = 0;
  aiSearchOutcome.value = {};
  inboxSorts.length = 0;
  taskAliases.clear();
  writes.length = 0;
  hold = null;
}

// Every task write the handlers served, so tests can assert what the UI sent.
export const writes: { method: string; id: string; body: unknown }[] = [];

// Makes the write handlers wait until the returned function is called, so a
// test can look at the optimistic state while the request is in flight.
let hold: Promise<void> | null = null;

export function holdWrites(): () => void {
  let release = () => {};
  hold = new Promise<void>((resolve) => {
    release = resolve;
  });
  return release;
}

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

// Old display IDs of tasks moved to another project, mapped to their task ID.
export const taskAliases = new Map<string, string>();

function findTask(id: unknown): Schemas["Task"] | undefined {
  const key = String(id).toUpperCase();
  const alias = taskAliases.get(key);
  if (alias !== undefined) return tasks.find((candidate) => candidate.id === alias);
  return tasks.find((candidate) => candidate.display_id.toUpperCase() === key);
}

function named<T extends { name: string }>(list: T[], name: string): T | undefined {
  return list.find((item) => item.name.toLowerCase() === name.toLowerCase());
}

function invalid(detail: string) {
  return HttpResponse.json({ title: "Unprocessable Entity", status: 422, detail }, { status: 422 });
}

type Patch = Schemas["UpdateTaskInput"];

// Applies the fields the web UI sends; unknown names are rejected the way the
// store rejects them.
function applyPatch(target: Schemas["Task"], patch: Patch): string | null {
  if (patch.title !== undefined) target.title = patch.title;
  if (patch.summary !== undefined) target.summary = patch.summary;
  if (patch.body !== undefined) target.body = patch.body;
  if (patch.clear_body) target.body = null;
  if (patch.priority !== undefined) target.priority = patch.priority;
  if (patch.clear_priority) target.priority = null;
  if (patch.status !== undefined) {
    const status = named(statuses, patch.status);
    if (!status) return `unknown status ${patch.status}`;
    target.status_id = status.id;
    target.status_name = status.name;
    target.status_category = status.category;
    target.completed_at = status.category === "done" ? createdAt : null;
  }
  if (patch.type !== undefined) {
    const type = named(taskTypes, patch.type);
    if (!type) return `unknown type ${patch.type}`;
    target.type_id = type.id;
    target.type_name = type.name;
  }
  if (patch.milestone !== undefined) {
    const milestone = named(milestones, patch.milestone);
    if (!milestone) return `unknown milestone ${patch.milestone}`;
    target.milestone_id = milestone.id;
    target.milestone_name = milestone.name;
  }
  if (patch.clear_milestone) {
    target.milestone_id = null;
    target.milestone_name = null;
  }
  if (patch.labels !== undefined) {
    const chosen: Schemas["LabelSummary"][] = [];
    for (const wanted of patch.labels ?? []) {
      const found = named(labels, wanted);
      if (!found) return `unknown label ${wanted}`;
      chosen.push(found);
    }
    target.labels = chosen
      .sort((a, b) => a.name.localeCompare(b.name))
      .map(({ id, name, color }) => ({ id, name, color }));
  }
  if (patch.parent !== undefined) {
    const parent = findTask(patch.parent);
    if (!parent) return `unknown parent ${patch.parent}`;
    target.parent_id = parent.id;
    target.parent_display_id = parent.display_id;
  }
  if (patch.clear_parent) {
    target.parent_id = null;
    target.parent_display_id = null;
  }
  target.updated_at = new Date().toISOString();
  return null;
}

// Moves the task in the array and renumbers every rank by position, which is
// enough for the list to come back in the new order.
function applyMove(target: Schemas["Task"], move: Schemas["MoveInput"]): string | null {
  const others = tasks.filter((candidate) => candidate !== target);
  let index: number;
  if (move.position === "top") index = 0;
  else if (move.position === "bottom") index = others.length;
  else {
    const anchorId = move.before ?? move.after;
    const anchor = others.findIndex(
      (candidate) => candidate.display_id.toUpperCase() === String(anchorId).toUpperCase(),
    );
    if (anchor === -1) return `unknown anchor ${anchorId}`;
    index = move.before !== undefined ? anchor : anchor + 1;
  }
  others.splice(index, 0, target);
  tasks.splice(0, tasks.length, ...others);
  tasks.forEach((candidate, position) => {
    candidate.rank = `a${position}`;
  });
  return null;
}

// A handler that answers every matching write with a 500, for tests of the
// revert path. Pass once to fail only the first request.
export function failWith500(method: "patch" | "post", path: string, opts: { once?: boolean } = {}) {
  return http[method](
    path,
    () =>
      HttpResponse.json(
        { title: "Internal Server Error", status: 500, detail: "database is locked" },
        { status: 500 },
      ),
    opts.once ? { once: true } : {},
  );
}

let createSeq = 0;

type CreateInput = Schemas["CreateTaskInput"];

// Appends the task the way the store does: the next number of the project, the
// default status and type unless named, and a rank that sorts first or last.
function createTask(prefix: string, input: CreateInput): Schemas["Task"] | string {
  const owner = projects.find((candidate) => candidate.prefix === prefix.toUpperCase());
  if (!owner) return "project not found";
  const status = input.status ? named(statuses, input.status) : statuses.find((s) => s.is_default);
  if (!status) return `unknown status ${input.status}`;
  const type = input.type ? named(taskTypes, input.type) : taskTypes.find((t) => t.is_default);
  if (!type) return `unknown type ${input.type}`;
  const milestone = input.milestone ? named(milestones, input.milestone) : undefined;
  if (input.milestone && !milestone) return `unknown milestone ${input.milestone}`;
  const number =
    Math.max(0, ...tasks.filter((t) => t.prefix === owner.prefix).map((t) => t.number)) + 1;
  createSeq += 1;
  // Uppercase sorts before the fixtures' lowercase ranks; a later top insert
  // gets a smaller number so it lands above the earlier one.
  const rank =
    input.position === "bottom"
      ? `z${String(createSeq).padStart(4, "0")}`
      : `A${String(9999 - createSeq).padStart(4, "0")}`;
  const created: Schemas["Task"] = {
    id: `01TASK${owner.prefix}${number}`,
    project_id: owner.id,
    prefix: owner.prefix,
    number,
    display_id: `${owner.prefix}-${number}`,
    title: input.title,
    summary: input.summary ?? "",
    body: input.body ?? null,
    type_id: type.id,
    type_name: type.name,
    status_id: status.id,
    status_name: status.name,
    status_category: status.category,
    priority: input.priority ?? null,
    rank,
    parent_id: null,
    parent_display_id: null,
    milestone_id: milestone?.id ?? null,
    milestone_name: milestone?.name ?? null,
    labels: [],
    completed_at: null,
    created_at: createdAt,
    updated_at: createdAt,
    refine_pending: false,
    refine_failed: false,
    agent_state: null,
  };
  tasks.push(created);
  return created;
}

function detailOf(target: Schemas["Task"]): Schemas["TaskDetail"] {
  const parent = tasks.find((candidate) => candidate.id === target.parent_id);
  const related = relations.flatMap(({ a, b, kind }) => {
    const other = a === target.display_id ? b : b === target.display_id ? a : null;
    const found = other === null ? undefined : findTask(other);
    return found ? [{ display_id: found.display_id, title: found.title, kind }] : [];
  });
  return {
    ...target,
    // The API sends a zero-value task when there is no parent.
    parent: parent ?? { ...target, id: "", display_id: "" },
    children: tasks.filter((candidate) => candidate.parent_id === target.id),
    related,
    comments: comments.filter((comment) => comment.task_id === target.id),
    activity: activity.filter((entry) => entry.task_id === target.id),
    refinements: [],
    pull_requests: [],
    branches: [],
    agent_sessions: [],
    images: [],
    schedule_template: schedules.some((item) => item.template.display_id === target.display_id)
      ? {
          schedule_id: schedules.find((item) => item.template.display_id === target.display_id)!.id,
        }
      : undefined,
    schedule_run: scheduleRuns.get(target.display_id),
  };
}

function conflict(detail: string) {
  return HttpResponse.json({ title: "Conflict", status: 409, detail }, { status: 409 });
}

type Ranked = { id: string; name: string; rank: string; is_default: boolean };

// Statuses and task types share their write endpoints' behavior: a ranked,
// single-default list whose members cannot be deleted while tasks use them.
function rankedHandlers<T extends Ranked>(
  list: T[],
  kind: "statuses" | "task-types",
  make: (id: string, body: never) => T,
  inUse: (id: string) => boolean,
  reassign: (from: string, to: T) => void,
  guard: (target: T) => string | null,
) {
  return [
    http.post(`*/api/v1/projects/:prefix/${kind}`, async ({ params, request }) => {
      const body = (await request.json()) as { name: string; is_default?: boolean };
      writes.push({ method: "POST", id: `${String(params.prefix)}/${kind}`, body });
      createSeq += 1;
      const created = make(`01NEW${kind}${createSeq}`, body as never);
      created.rank = `z${String(createSeq).padStart(4, "0")}`;
      if (body.is_default) for (const item of list) item.is_default = false;
      list.push(created);
      return HttpResponse.json(created, { status: 201 });
    }),
    http.patch(`*/api/v1/${kind}/:id`, async ({ params, request }) => {
      const body = (await request.json()) as Partial<T> & { category?: string };
      writes.push({ method: "PATCH", id: String(params.id), body });
      const target = list.find((item) => item.id === params.id);
      if (!target) return notFound("not found");
      if (body.name !== undefined) target.name = body.name;
      if (body.category !== undefined) Object.assign(target, { category: body.category });
      if (body.is_default) for (const item of list) item.is_default = item === target;
      return HttpResponse.json(target);
    }),
    http.delete(`*/api/v1/${kind}/:id`, ({ params, request }) => {
      const replaceWith = new URL(request.url).searchParams.get("replace_with");
      writes.push({
        method: "DELETE",
        id: String(params.id),
        body: replaceWith === null ? null : { replace_with: replaceWith },
      });
      const target = list.find((item) => item.id === params.id);
      if (!target) return notFound("not found");
      const blocked = guard(target);
      if (blocked !== null) return conflict(blocked);
      if (inUse(target.id)) {
        const replacement = list.find((item) => item.id === replaceWith);
        if (!replacement) return conflict("in use by tasks; pass replace_with");
        reassign(target.id, replacement);
      }
      list.splice(list.indexOf(target), 1);
      return new HttpResponse(null, { status: 204 });
    }),
    http.post(`*/api/v1/${kind}/:id/move`, async ({ params, request }) => {
      const body = (await request.json()) as Schemas["MoveInput"];
      writes.push({ method: "POST", id: String(params.id), body });
      const target = list.find((item) => item.id === params.id);
      if (!target) return notFound("not found");
      const others = list.filter((item) => item !== target);
      const anchorId = body.before ?? body.after;
      const anchor = others.findIndex((item) => item.id === anchorId);
      if (anchor === -1) return invalid(`unknown anchor ${anchorId}`);
      others.splice(body.before !== undefined ? anchor : anchor + 1, 0, target);
      list.splice(0, list.length, ...others);
      list.forEach((item, position) => {
        item.rank = `a${position}`;
      });
      return HttpResponse.json(target);
    }),
  ];
}

const lookupHandlers = [
  ...rankedHandlers<Schemas["Status"]>(
    statuses,
    "statuses",
    (id, body: { name: string; category: Schemas["Status"]["category"] }) => ({
      id,
      project_id: "01PROJMOD",
      name: body.name,
      category: body.category,
      rank: "",
      is_default: false,
      created_at: createdAt,
      updated_at: createdAt,
    }),
    (id) => tasks.some((candidate) => candidate.status_id === id),
    (from, to) => {
      for (const candidate of tasks) {
        if (candidate.status_id !== from) continue;
        candidate.status_id = to.id;
        candidate.status_name = to.name;
        candidate.status_category = to.category;
      }
    },
    (target) => {
      if (target.is_default) return "the default status cannot be deleted";
      const peers = statuses.filter((item) => item.category === target.category);
      if (peers.length === 1 && (target.category === "done" || target.category === "canceled")) {
        return `at least one ${target.category} status is required`;
      }
      return null;
    },
  ),
  ...rankedHandlers<Schemas["TaskType"]>(
    taskTypes,
    "task-types",
    (id, body: { name: string }) => ({
      id,
      project_id: "01PROJMOD",
      name: body.name,
      rank: "",
      is_default: false,
      created_at: createdAt,
      updated_at: createdAt,
    }),
    (id) => tasks.some((candidate) => candidate.type_id === id),
    (from, to) => {
      for (const candidate of tasks) {
        if (candidate.type_id !== from) continue;
        candidate.type_id = to.id;
        candidate.type_name = to.name;
      }
    },
    (target) => (target.is_default ? "the default type cannot be deleted" : null),
  ),
  http.post("*/api/v1/projects", async ({ request }) => {
    const body = (await request.json()) as Schemas["CreateProjectInput"];
    writes.push({ method: "POST", id: "projects", body });
    const created = project(`01PROJ${body.prefix}`, body.prefix, body.name, 0);
    projects.push(created);
    return HttpResponse.json(created, { status: 201 });
  }),
  http.patch("*/api/v1/comments/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UpdateCommentInput"];
    writes.push({ method: "PATCH", id: String(params.id), body });
    const target = comments.find((item) => item.id === params.id);
    if (!target) return notFound("not found");
    target.body = body.body;
    target.updated_at = "2026-10-24T12:30:00.000000000Z";
    return HttpResponse.json(target);
  }),
  http.delete("*/api/v1/comments/:id", ({ params }) => {
    writes.push({ method: "DELETE", id: String(params.id), body: null });
    const at = comments.findIndex((item) => item.id === params.id);
    if (at < 0) return notFound("not found");
    comments.splice(at, 1);
    return new HttpResponse(null, { status: 204 });
  }),
  http.post("*/api/v1/projects/:prefix/repository", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["CreateRepositoryInput"];
    writes.push({ method: "POST", id: `${String(params.prefix)}/repository`, body });
    const target = projects.find((candidate) => candidate.prefix === params.prefix);
    if (!target) return notFound("project not found");
    target.repo_path = `/repos/${target.prefix.toLowerCase()}`;
    target.repo_managed = true;
    target.repo_clone_url = body.url ?? "";
    if (!body.url) target.integration = "local-merge";
    return HttpResponse.json(target);
  }),
  http.patch("*/api/v1/projects/:prefix", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UpdateProjectInput"];
    writes.push({ method: "PATCH", id: String(params.prefix), body });
    const target = projects.find((candidate) => candidate.prefix === params.prefix);
    if (!target) return notFound("project not found");
    if (body.name !== undefined) target.name = body.name;
    if (body.description !== undefined) target.description = body.description;
    if (body.prefix !== undefined) target.prefix = body.prefix;
    // The server stores an empty string as null.
    if (body.repo_path !== undefined) target.repo_path = body.repo_path || null;
    if (body.refine_language !== undefined) target.refine_language = body.refine_language || null;
    if (body.agent_local_files !== undefined) target.agent_local_files = body.agent_local_files;
    if (body.instruction_paths !== undefined) target.instruction_paths = body.instruction_paths;
    if (body.refine_instructions !== undefined)
      target.refine_instructions = body.refine_instructions;
    if (body.launch_template !== undefined) target.launch_template = body.launch_template;
    if (body.integration !== undefined) target.integration = body.integration;
    if (body.auto_merge_check_source !== undefined)
      target.auto_merge_check_source =
        body.auto_merge_check_source as typeof target.auto_merge_check_source;
    if (body.work_kinds !== undefined) target.work_kinds = body.work_kinds;
    if (body.archived !== undefined) {
      if (body.archived && target.inbox) {
        return invalid(
          `project ${target.prefix} is the inbox; clear the inbox flag before archiving it`,
        );
      }
      target.archived_at = body.archived ? createdAt : null;
    }
    if (body.inbox !== undefined) {
      // At most one inbox, as the server's unique index keeps it.
      if (body.inbox) for (const other of projects) other.inbox = false;
      target.inbox = body.inbox;
    }
    return HttpResponse.json(target);
  }),
];

export const handlers = [
  // No Remote Runner: everything runs on the server.
  http.get("*/api/v1/runners", () => HttpResponse.json([])),
  http.get("*/api/v1/runner-jobs", () => HttpResponse.json([])),
  // No server token, so no way to open a terminal.
  http.get("*/api/v1/terminals", () => HttpResponse.json({ available: false, terminals: [] })),
  http.get("*/api/v1/runner-defaults", () => HttpResponse.json([])),
  http.get("*/api/v1/projects/:prefix/runners", () => HttpResponse.json([])),
  ...lookupHandlers,
  http.get("*/api/v1/health", () => HttpResponse.json({ status: "ok", version: "5d3ae9e" })),
  http.get("*/api/v1/binaries", () =>
    HttpResponse.json({
      binaries: [
        {
          name: "claude",
          available: true,
          path: "/usr/local/bin/claude",
          version: "2.1.0 (Claude Code)",
          detected_at: "2026-11-07T00:00:00Z",
        },
        {
          name: "codex",
          available: false,
          reason: "codex not found: tried PATH",
          detected_at: "2026-11-07T00:00:00Z",
        },
      ],
    } satisfies Schemas["BinariesStatus"]),
  ),
  http.get("*/api/v1/agent-sessions/attention", () => HttpResponse.json({ items: [] })),
  http.get("*/api/v1/refine/status", () =>
    HttpResponse.json({
      available: true,
      default_language: "Japanese",
      default_backend: "claude",
      backends: [
        { name: "claude", available: true },
        { name: "codex", available: true },
      ],
      model: null,
      running: [],
    } satisfies Schemas["RefineStatus"]),
  ),
  http.get("*/api/v1/settings", () =>
    HttpResponse.json({
      refine_model: null,
      refine_model_default: null,
      refine_check_model: null,
      refine_check_model_default: "haiku",
      refine_light_model: null,
      refine_light_model_default: "haiku",
      refine_codex_light_model: null,
      refine_codex_light_model_default: "",
      refine_codex_model: null,
      refine_codex_model_default: null,
      refine_codex_check_model: null,
      refine_codex_check_model_default: null,
      refine_auto_start_delay: null,
      refine_auto_start_delay_default: "5m",
      refine_auto_start_limit: null,
      refine_auto_start_limit_default: 1,
      refine_auto_fallbacks: [],
      merge_method: null,
      merge_method_default: "merge",
      launch_template: null,
      launch_template_default: "Work on {id}. Reply in {language}.",
      pr_watch_minutes: 30,
      agent_events_retention_days: 90,
      ...autoStartFixture,
      ...noAgentDefaults,
    } satisfies Schemas["Settings"]),
  ),
  http.patch("*/api/v1/settings", async ({ request }) => {
    const body = (await request.json()) as Schemas["UpdateSettingsInput"];
    return HttpResponse.json({
      refine_model: body.refine_model || null,
      refine_model_default: null,
      refine_check_model: body.refine_check_model || null,
      refine_check_model_default: "haiku",
      refine_light_model: body.refine_light_model ?? null,
      refine_light_model_default: "haiku",
      refine_codex_light_model: body.refine_codex_light_model ?? null,
      refine_codex_light_model_default: "",
      refine_codex_model: null,
      refine_codex_model_default: null,
      refine_codex_check_model: null,
      refine_codex_check_model_default: null,
      refine_auto_start_delay: body.refine_auto_start_delay || null,
      refine_auto_start_delay_default: "5m",
      refine_auto_start_limit: body.refine_auto_start_limit || null,
      refine_auto_start_limit_default: 1,
      refine_auto_fallbacks: [],
      merge_method: null,
      merge_method_default: "merge",
      launch_template: body.launch_template || null,
      launch_template_default: "Work on {id}. Reply in {language}.",
      pr_watch_minutes: body.pr_watch_minutes ?? 30,
      agent_events_retention_days: body.agent_events_retention_days ?? 90,
      ...autoStartFixture,
      ...noAgentDefaults,
      agent_model: body.agent_model || null,
      agent_effort: body.agent_effort || null,
      agent_mode: body.agent_mode || null,
      agent_backend: body.agent_backend || null,
      agent_codex_model: body.agent_codex_model || null,
      agent_codex_effort: body.agent_codex_effort || null,
      agent_codex_mode: body.agent_codex_mode || null,
      agent_auto_resume: body.agent_auto_resume ?? null,
    } satisfies Schemas["Settings"]);
  }),
  http.put("*/api/v1/agent-auto-start/override", async ({ request }) => {
    const body = (await request.json()) as Schemas["SetAutoStartOverrideInput"];
    const since = new Date("2026-11-02T10:00:00Z");
    return HttpResponse.json({
      mode: body.mode,
      since: since.toISOString(),
      until: new Date(since.getTime() + body.hours * 3600000).toISOString(),
    } satisfies Schemas["AutoStartOverride"]);
  }),
  http.delete("*/api/v1/agent-auto-start/override", () => new HttpResponse(null, { status: 204 })),
  // Available like the other status defaults, so a test that expects agent
  // controls to be hidden has to say so instead of passing by accident.
  http.get("*/api/v1/agent-sessions/status", () =>
    HttpResponse.json({
      available: true,
      reason: "",
      finish_available: true,
    } satisfies Schemas["AgentStatus"]),
  ),
  // No usage reported unless a test says so, so no backend counts as at its limit.
  http.get("*/api/v1/agent-sessions/rate-limit", () =>
    HttpResponse.json({
      received_at: null,
      five_hour: null,
      seven_day: null,
    } satisfies Schemas["AgentRateLimit"]),
  ),
  // No background job unless a test says so.
  http.get("*/api/v1/tasks/:id/auto-close", () =>
    HttpResponse.json({ enabled: false, close: false, reasons: [], basis: [] }),
  ),
  http.get("*/api/v1/agent-jobs", () => HttpResponse.json({ items: [] })),
  http.get("*/api/v1/projects", () =>
    HttpResponse.json(projects.filter((candidate) => candidate.archived_at === null)),
  ),
  http.get("*/api/v1/projects/:prefix/statuses", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json(statuses) : notFound("project not found"),
  ),
  http.get("*/api/v1/projects/:prefix/task-types", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json(taskTypes) : notFound("project not found"),
  ),
  // No help chats unless a test says otherwise.
  http.get("*/api/v1/help-chats", () => HttpResponse.json({ items: [] })),
  // No chats unless a test says otherwise; the palette asks for them.
  http.get("*/api/v1/projects/:prefix/chats", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json({ items: [] }) : notFound("project not found"),
  ),
  http.get("*/api/v1/projects/:prefix/milestones", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json(milestones) : notFound("project not found"),
  ),
  http.post("*/api/v1/projects/:prefix/milestones", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["CreateMilestoneInput"];
    writes.push({ method: "POST", id: `${String(params.prefix)}/milestones`, body });
    createSeq += 1;
    const created = milestone(100 + createSeq, {
      name: body.name,
      description: body.description,
      target_date: body.target_date ?? null,
      completed_at: null,
      open: 0,
      done: 0,
    });
    // Uppercase sorts before the fixtures' lowercase ranks, so a "z" prefix
    // keeps new milestones last.
    created.rank = `z${String(createSeq).padStart(4, "0")}`;
    milestones.push(created);
    await hold;
    return HttpResponse.json(created);
  }),
  http.patch("*/api/v1/milestones/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UpdateMilestoneInput"];
    writes.push({ method: "PATCH", id: String(params.id), body });
    const target = milestones.find((candidate) => candidate.id === params.id);
    if (!target) return notFound("milestone not found");
    if (body.name !== undefined) target.name = body.name;
    if (body.description !== undefined) target.description = body.description;
    if (body.target_date !== undefined) target.target_date = body.target_date;
    if (body.clear_target_date) target.target_date = null;
    if (body.completed !== undefined) target.completed_at = body.completed ? createdAt : null;
    return HttpResponse.json(target);
  }),
  http.post("*/api/v1/milestones/:id/move", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["MoveInput"];
    writes.push({ method: "POST", id: String(params.id), body });
    const target = milestones.find((candidate) => candidate.id === params.id);
    if (!target) return notFound("milestone not found");
    const others = milestones.filter((candidate) => candidate !== target);
    const anchorId = body.before ?? body.after;
    const anchor = others.findIndex((candidate) => candidate.id === anchorId);
    if (anchor === -1) return invalid(`unknown anchor ${anchorId}`);
    others.splice(body.before !== undefined ? anchor : anchor + 1, 0, target);
    milestones.splice(0, milestones.length, ...others);
    milestones.forEach((candidate, position) => {
      candidate.rank = `a${position}`;
    });
    return HttpResponse.json(target);
  }),
  http.delete("*/api/v1/milestones/:id", ({ params }) => {
    writes.push({ method: "DELETE", id: String(params.id), body: null });
    const index = milestones.findIndex((candidate) => candidate.id === params.id);
    if (index === -1) return notFound("milestone not found");
    milestones.splice(index, 1);
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/projects/:prefix/labels", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json(labels) : notFound("project not found"),
  ),
  http.post("*/api/v1/projects/:prefix/labels", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["CreateLabelInput"];
    writes.push({ method: "POST", id: `${String(params.prefix)}/labels`, body });
    if (named(labels, body.name)) return conflict(`label ${body.name} exists`);
    createSeq += 1;
    const created = label(100 + createSeq, {
      name: body.name,
      color: body.color,
      description: body.description,
    });
    labels.push(created);
    labels.sort((a, b) => a.name.toLowerCase().localeCompare(b.name.toLowerCase()));
    await hold;
    return HttpResponse.json(created);
  }),
  http.patch("*/api/v1/labels/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UpdateLabelInput"];
    writes.push({ method: "PATCH", id: String(params.id), body });
    const target = labels.find((candidate) => candidate.id === params.id);
    if (!target) return notFound("label not found");
    if (body.name !== undefined) target.name = body.name;
    if (body.color !== undefined) target.color = body.color;
    if (body.description !== undefined) target.description = body.description;
    return HttpResponse.json(target);
  }),
  http.delete("*/api/v1/labels/:id", ({ params }) => {
    writes.push({ method: "DELETE", id: String(params.id), body: null });
    const index = labels.findIndex((candidate) => candidate.id === params.id);
    if (index === -1) return notFound("label not found");
    labels.splice(index, 1);
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/projects/:prefix/schedules", ({ params }) =>
    knownProject(params.prefix) ? HttpResponse.json(schedules) : notFound("project not found"),
  ),
  http.post("*/api/v1/projects/:prefix/schedules", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["CreateScheduleInput"];
    writes.push({ method: "POST", id: `${String(params.prefix)}/schedules`, body });
    createSeq += 1;
    const created: Schemas["ScheduleSummary"] = {
      id: `01SCHED${100 + createSeq}`,
      template: {
        id: `01TASKMOD${100 + createSeq}`,
        display_id: `MOD-${100 + createSeq}`,
        title: body.title,
      },
      cron: body.cron,
      status: body.status ?? null,
      enabled: body.enabled ?? true,
      skip_if_open: body.skip_if_open ?? false,
      next_runs: [new Date(Date.now() + 3_600_000).toISOString()],
      last_task: null,
      created_at: createdAt,
      updated_at: createdAt,
    };
    schedules.push(created);
    return HttpResponse.json(created);
  }),
  http.patch("*/api/v1/schedules/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UpdateScheduleInput"];
    writes.push({ method: "PATCH", id: String(params.id), body });
    const target = schedules.find((candidate) => candidate.id === params.id);
    if (!target) return notFound("schedule not found");
    if (body.cron !== undefined) target.cron = body.cron;
    if (body.status !== undefined) target.status = body.status;
    if (body.clear_status) target.status = null;
    if (body.skip_if_open !== undefined) target.skip_if_open = body.skip_if_open;
    if (body.enabled !== undefined) {
      target.enabled = body.enabled;
      target.next_runs = body.enabled ? [new Date(Date.now() + 3_600_000).toISOString()] : [];
    }
    return HttpResponse.json(target);
  }),
  http.delete("*/api/v1/schedules/:id", ({ params }) => {
    writes.push({ method: "DELETE", id: String(params.id), body: null });
    const index = schedules.findIndex((candidate) => candidate.id === params.id);
    if (index === -1) return notFound("schedule not found");
    schedules.splice(index, 1);
    return new HttpResponse(null, { status: 204 });
  }),
  // "bad" stands for any expression the server rejects.
  http.get("*/api/v1/cron/preview", ({ request }) => {
    const expr = new URL(request.url).searchParams.get("expr") ?? "";
    if (expr === "" || expr.includes("bad")) return invalid("cron: expected five fields");
    const base = Date.UTC(2030, 0, 1, 9, 0);
    return HttpResponse.json({
      next: [0, 1, 2, 3, 4].map((day) => new Date(base + day * 86_400_000).toISOString()),
    });
  }),
  http.get("*/api/v1/work-kinds", () =>
    HttpResponse.json({ work_kinds: workKinds, presets: workKindPresets }),
  ),
  http.post("*/api/v1/work-kinds", async ({ request }) => {
    const body = (await request.json()) as Schemas["CreateWorkKindInput"];
    writes.push({ method: "POST", id: "work-kinds", body });
    if (workKinds.some((kind) => kind.name.toLowerCase() === body.name.toLowerCase())) {
      return conflict(`work kind ${body.name} exists`);
    }
    createSeq += 1;
    const created = workKind(100 + createSeq, body);
    workKinds.push(created);
    return HttpResponse.json(created, { status: 201 });
  }),
  http.patch("*/api/v1/work-kinds/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UpdateWorkKindInput"];
    writes.push({ method: "PATCH", id: String(params.id), body });
    const target = workKinds.find((candidate) => candidate.id === params.id);
    if (!target) return notFound("work kind not found");
    Object.assign(target, body);
    return HttpResponse.json(target);
  }),
  http.delete("*/api/v1/work-kinds/:id", ({ params }) => {
    writes.push({ method: "DELETE", id: String(params.id), body: null });
    const index = workKinds.findIndex((candidate) => candidate.id === params.id);
    if (index === -1) return notFound("work kind not found");
    workKinds.splice(index, 1);
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/saved-filters", () => HttpResponse.json(savedFilters)),
  http.post("*/api/v1/saved-filters", async ({ request }) => {
    const body = (await request.json()) as Schemas["CreateSavedFilterInput"];
    writes.push({ method: "POST", id: "saved-filters", body });
    createSeq += 1;
    const created: Schemas["SavedFilter"] = {
      id: `01FILTER${createSeq}`,
      name: body.name,
      query: body.query ?? "",
      text: body.text ?? "",
      judge: body.judge ?? false,
      created_at: "2026-11-28T00:00:00Z",
      updated_at: "2026-11-28T00:00:00Z",
    };
    savedFilters.push(created);
    const search = aiSearches.find((candidate) => candidate.id === body.search_id);
    // As on the server: saved_filter_id stays the filter the run started from.
    if (search) search.saved = true;
    return HttpResponse.json(created, { status: 201 });
  }),
  http.patch("*/api/v1/saved-filters/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UpdateSavedFilterInput"];
    writes.push({ method: "PATCH", id: String(params.id), body });
    const target = savedFilters.find((candidate) => candidate.id === params.id);
    if (!target) return notFound("saved filter not found");
    Object.assign(target, body);
    return HttpResponse.json(target);
  }),
  http.delete("*/api/v1/saved-filters/:id", ({ params }) => {
    writes.push({ method: "DELETE", id: String(params.id), body: null });
    const index = savedFilters.findIndex((candidate) => candidate.id === params.id);
    if (index === -1) return notFound("saved filter not found");
    savedFilters.splice(index, 1);
    return new HttpResponse(null, { status: 204 });
  }),
  http.post("*/api/v1/projects/:prefix/tasks", async ({ params, request }) => {
    const body = (await request.json()) as CreateInput;
    writes.push({ method: "POST", id: String(params.prefix), body });
    await hold;
    const created = createTask(String(params.prefix), body);
    return typeof created === "string" ? invalid(created) : HttpResponse.json(created);
  }),
  http.patch("*/api/v1/tasks/:id", async ({ params, request }) => {
    const body = (await request.json()) as Patch;
    writes.push({ method: "PATCH", id: String(params.id), body });
    await hold;
    const target = findTask(params.id);
    if (!target) return notFound("task not found");
    const problem = applyPatch(target, body);
    return problem === null ? HttpResponse.json(target) : invalid(problem);
  }),
  http.post("*/api/v1/tasks/:id/move", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["MoveInput"];
    writes.push({ method: "POST", id: String(params.id), body });
    await hold;
    const target = findTask(params.id);
    if (!target) return notFound("task not found");
    const problem = applyMove(target, body);
    return problem === null ? HttpResponse.json(target) : invalid(problem);
  }),
  http.post("*/api/v1/tasks/:id/project", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["MoveTaskToProjectInput"];
    writes.push({ method: "POST", id: `${String(params.id)}/project`, body });
    await hold;
    const target = findTask(params.id);
    if (!target) return notFound("task not found");
    const to = projects.find((p) => p.prefix === body.project.toUpperCase());
    if (!to || to.prefix === target.prefix) return invalid(`cannot move to ${body.project}`);
    const old = target.display_id;
    taskAliases.set(old, target.id);
    const number = to.next_task_number;
    to.next_task_number += 1;
    Object.assign(target, {
      project_id: to.id,
      prefix: to.prefix,
      number,
      display_id: `${to.prefix}-${number}`,
    });
    return HttpResponse.json({ task: target, old_display_id: old, changes: [] });
  }),
  // Newest move first, like the server; a task back in the project is left out.
  http.get("*/api/v1/projects/:prefix/moved-out", ({ params }) => {
    const prefix = String(params.prefix).toUpperCase();
    const seen = new Set<string>();
    const out: Schemas["MovedOutTask"][] = [];
    for (const [old, id] of [...taskAliases].reverse()) {
      const task = tasks.find((candidate) => candidate.id === id);
      if (!task || !old.startsWith(`${prefix}-`) || task.prefix === prefix || seen.has(id))
        continue;
      seen.add(id);
      out.push({ old_display_id: old, moved_at: createdAt, task });
    }
    return HttpResponse.json(out);
  }),
  http.get("*/api/v1/tasks/:id", ({ params }) => {
    const target = findTask(params.id);
    return target ? HttpResponse.json(detailOf(target)) : notFound("task not found");
  }),
  http.get("*/api/v1/tasks/:id/descendants", ({ params }) => {
    const target = findTask(params.id);
    if (!target) return notFound("task not found");
    // Depth first in rank order, like the server.
    const below = (id: string): Schemas["Task"][] =>
      tasks
        .filter((candidate) => candidate.parent_id === id)
        .sort((a, b) => (a.rank < b.rank ? -1 : a.rank > b.rank ? 1 : 0))
        .flatMap((child) => [child, ...below(child.id)]);
    return HttpResponse.json(below(target.id));
  }),
  http.post("*/api/v1/tasks/:id/pull-requests/refresh", ({ params }) => {
    const target = findTask(params.id);
    return target ? HttpResponse.json(detailOf(target)) : notFound("task not found");
  }),
  http.post("*/api/v1/tasks/:id/comments", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["CreateCommentInput"];
    writes.push({ method: "POST", id: `${String(params.id)}/comments`, body });
    const target = findTask(params.id);
    if (!target) return notFound("task not found");
    const at = new Date().toISOString();
    const created = {
      id: `01CMT${comments.length + 1}`,
      task_id: target.id,
      body: body.body,
      actor: "owner",
      created_at: at,
      updated_at: at,
      images: [],
    };
    comments.push(created);
    return HttpResponse.json(created);
  }),
  http.post("*/api/v1/tasks/:id/relations", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["RelationInput"];
    writes.push({ method: "POST", id: `${String(params.id)}/relations`, body });
    const target = findTask(params.id);
    const other = findTask(body.other);
    if (!target || !other) return notFound("task not found");
    relations.push({ a: target.display_id, b: other.display_id, kind: body.kind ?? "related" });
    return HttpResponse.json({});
  }),
  http.delete("*/api/v1/tasks/:id/relations/:other", ({ params }) => {
    writes.push({
      method: "DELETE",
      id: `${String(params.id)}/relations/${String(params.other)}`,
      body: null,
    });
    const target = findTask(params.id);
    const other = findTask(params.other);
    if (!target || !other) return notFound("task not found");
    const index = relations.findIndex(
      (link) =>
        (link.a === target.display_id && link.b === other.display_id) ||
        (link.b === target.display_id && link.a === other.display_id),
    );
    if (index !== -1) relations.splice(index, 1);
    return new HttpResponse(null, { status: 204 });
  }),
  http.get("*/api/v1/projects/:prefix/inbox-sorts", ({ params }) => {
    const prefix = String(params.prefix).toUpperCase();
    const latest = new Map<string, Schemas["InboxSort"]>();
    for (const sort of inboxSorts) latest.set(sort.task_id, sort);
    return HttpResponse.json(
      [...latest.values()].filter(
        (sort) => tasks.find((t) => t.id === sort.task_id)?.prefix === prefix,
      ),
    );
  }),
  http.get("*/api/v1/tasks/:id/inbox-sorts", ({ params }) => {
    const target = findTask(params.id);
    return HttpResponse.json(inboxSorts.filter((sort) => sort.task_id === target?.id).slice(-1));
  }),
  http.post("*/api/v1/tasks/:id/inbox-sorts", ({ params }) => {
    writes.push({ method: "POST", id: `${String(params.id)}/inbox-sorts`, body: null });
    const target = findTask(params.id);
    if (!target) return notFound("task not found");
    const sort = inboxSortOf(target.id, { state: "running", decision: "", outcome: "" });
    inboxSorts.push(sort);
    return HttpResponse.json(sort, { status: 201 });
  }),
  http.post("*/api/v1/projects/:prefix/ai-searches", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["StartAISearchInput"];
    writes.push({ method: "POST", id: `${String(params.prefix)}/ai-searches`, body });
    createSeq += 1;
    const search: Schemas["AISearch"] = {
      id: `01SEARCH${createSeq}`,
      project: String(params.prefix),
      text: body.text,
      state: "succeeded",
      actor: "owner",
      backend: "claude",
      query: "",
      remainder: "",
      judged: false,
      compared: 0,
      matches: [],
      error: "",
      saved: body.saved_filter_id !== undefined,
      saved_filter_id: body.saved_filter_id ?? "",
      created_at: "2026-12-06T00:00:00Z",
      finished_at: "2026-12-06T00:00:10Z",
      ...aiSearchOutcome.value,
    };
    aiSearches.push(search);
    return HttpResponse.json(search, { status: 201 });
  }),
  http.get("*/api/v1/ai-searches/:id", ({ params }) => {
    const search = aiSearches.find((candidate) => candidate.id === params.id);
    if (!search) return notFound("AI search not found");
    return HttpResponse.json(search);
  }),
  http.get("*/api/v1/projects/:prefix/ai-search-stats", () =>
    HttpResponse.json({
      searches: 0,
      oldest: null,
      newest: null,
      succeeded: 0,
      failed: 0,
      running: 0,
      filter_only: 0,
      judged: 0,
      saved: 0,
      from_saved_filter: 0,
      average_seconds: 0,
      longest_seconds: 0,
      backends: [],
      conditions: [],
      judged_searches: [],
      failures: [],
    } satisfies Schemas["AISearchStats"]),
  ),
  http.get("*/api/v1/tasks/:id/relation-scans", () => HttpResponse.json(relationScans.slice(-1))),
  http.post("*/api/v1/tasks/:id/relation-scans", ({ params }) => {
    writes.push({ method: "POST", id: `${String(params.id)}/relation-scans`, body: null });
    const scan: Schemas["RelationScan"] = {
      id: "scan-new",
      task_id: "t1",
      state: "running",
      actor: "owner",
      backend: "claude",
      compared: 0,
      error: "",
      created_at: "2026-01-01T00:00:00Z",
      finished_at: null,
      candidates: [],
    };
    relationScans.push(scan);
    return HttpResponse.json(scan, { status: 201 });
  }),
  http.patch("*/api/v1/relation-candidates/:id", async ({ params, request }) => {
    const body = (await request.json()) as Schemas["UpdateRelationCandidateInput"];
    writes.push({ method: "PATCH", id: `relation-candidates/${String(params.id)}`, body });
    for (const scan of relationScans) {
      const found = scan.candidates?.find((c) => c.id === params.id);
      if (found) {
        found.status = body.status;
        return HttpResponse.json(found);
      }
    }
    return notFound("candidate not found");
  }),
  http.get("*/api/v1/search", ({ request }) => {
    const q = new URL(request.url).searchParams.get("q") ?? "";
    const scope = /(?:^|\s)project:(\S+)/.exec(q)?.[1]?.toUpperCase();
    const text = q
      .replace(/(?:^|\s)project:\S+/g, "")
      .trim()
      .toLowerCase();
    const hits = tasks
      .filter(
        (candidate) =>
          (scope === undefined || candidate.prefix === scope) &&
          (candidate.title.toLowerCase().includes(text) ||
            candidate.display_id.toLowerCase().includes(text)),
      )
      .map((candidate) => ({ task: candidate, snippet: candidate.title }));
    return HttpResponse.json({ hits });
  }),
  http.get("*/api/v1/tasks", ({ request }) => {
    const q = new URL(request.url).searchParams.get("q") ?? "";
    return HttpResponse.json({ items: listTasks(q), next_cursor: "" });
  }),
];

export function agentJob(over: Partial<Schemas["AgentJob"]> = {}): Schemas["AgentJob"] {
  return {
    actor: "claude-code",
    created_at: "2026-11-02T10:00:00Z",
    display_id: "MOD-1",
    error: "",
    finished_at: null,
    id: "01JOB0",
    kept_worktrees: null,
    kind: "finish",
    merge: null,
    merged: null,
    session_id: "",
    state: "running",
    status: "",
    task_id: "01TASK",
    ...over,
  };
}
