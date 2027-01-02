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
export type Schedule = Schemas["ScheduleSummary"];
export type WorkKind = Schemas["WorkKind"];
export type SavedFilter = Schemas["SavedFilter"];
export type AISearch = Schemas["AISearch"];
export type WorkKindPreset = Schemas["WorkKindPreset"];
export type Project = Schemas["ProjectSummary"];
export type InboxSort = Schemas["InboxSort"];
export type SearchHit = Schemas["SearchHit"];
export type UpdateTaskInput = Schemas["UpdateTaskInput"];
export type CreateTaskInput = Schemas["CreateTaskInput"];
export type MoveInput = Schemas["MoveInput"];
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
export type MergeMethod = "merge" | "squash" | "rebase";
export type FinishCandidate = Schemas["PRStatus"];
export type MergeResult = Schemas["MergeResult"];
export type AgentJob = Schemas["AgentJob"];
export type ProjectBranches = Schemas["ProjectBranches"];
export type ProjectBranch = Schemas["ProjectBranch"];
export type BranchBase = Schemas["BranchBase"];
export type BranchGraph = Schemas["BranchGraph"];
export type GraphCommit = Schemas["GraphCommit"];
export type GraphTag = Schemas["GraphTag"];
export type MoveTaskToProjectResult = Schemas["MoveTaskToProjectResult"];
export type MoveChange = Schemas["MoveChange"];
export type MovedOutTask = Schemas["MovedOutTask"];

export type Runner = Schemas["Runner"];
export type RunnerJob = Schemas["RunnerJob"];
export type RunnerWait = Schemas["RunnerWait"];
export type RunnerEnrollment = Schemas["RunnerEnrollment"];
export type ProjectRunner = Schemas["ProjectRunner"];
export type ProjectRunnerInput = Schemas["ProjectRunnerInput"];
export type AgentMessage = Schemas["AgentMessage"];

export type Terminal = Schemas["Terminal"];
export type TerminalList = Schemas["TerminalList"];

export type DiskReport = Schemas["DiskReport"];
export type DiskRunner = Schemas["DiskRunner"];
export type DiskWorktree = Schemas["DiskWorktree"];
