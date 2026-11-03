import type { components } from "./schema";

type Schemas = components["schemas"];

export type Task = Schemas["Task"];
export type TaskDetail = Schemas["TaskDetail"];
export type Status = Schemas["Status"];
export type StatusCategory = Task["status_category"];
export type TaskType = Schemas["TaskType"];
// The milestones endpoint lists summaries (with task counts), and that is the
// shape every screen works with.
export type Milestone = Schemas["MilestoneSummary"];
export type Label = Schemas["LabelSummary"];
export type UpdateLabelInput = Schemas["UpdateLabelInput"];
export type Project = Schemas["ProjectSummary"];
export type SearchHit = Schemas["SearchHit"];
export type UpdateTaskInput = Schemas["UpdateTaskInput"];
export type CreateTaskInput = Schemas["CreateTaskInput"];
export type MoveInput = Schemas["MoveInput"];
export type PaseoStatus = Schemas["PaseoStatus"];
export type PaseoProvider = Schemas["Provider"];
export type PaseoStartInput = Schemas["PaseoStartRequest"];
export type PaseoStartResult = Schemas["PaseoStartResult"];
export type AgentSession = Schemas["AgentSession"];
export type AgentChat = Schemas["AgentChat"];
export type ChatStartInput = Schemas["ChatStartRequest"];
export type AgentEvent = Schemas["AgentEvent"];
export type AgentRateLimit = Schemas["AgentRateLimit"];
export type RateLimitWindow = Schemas["RateLimitWindow"];
export type AgentStatus = Schemas["AgentStatus"];
export type AgentStartInput = Schemas["AgentStartRequest"];
export type AgentAnswerInput = Schemas["AgentAnswerInputBody"];
export type AgentChange = Schemas["Change"];
export type FinishCandidate = Schemas["PRStatus"];
export type MergeResult = Schemas["MergeResult"];
export type AgentJob = Schemas["AgentJob"];
