package model

import (
	"encoding/json"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// AgentState is the state of an agent session (design 4.6).
type AgentState string

const (
	AgentStarting       AgentState = "starting"
	AgentRunning        AgentState = "running"
	AgentRequiresAction AgentState = "requires_action"
	AgentIdle           AgentState = "idle"
	AgentStopped        AgentState = "stopped"
	AgentFailed         AgentState = "failed"
	AgentFinished       AgentState = "finished"
)

// Why milepost stopped reacting to a pull request of a session and waits for the
// owner (AgentSession.Attention).
const (
	AttentionCIFailing = "CI failing"
	AttentionConflict  = "Conflict"
	// The gated auto-merge stopped at the checks or at the merge itself, and
	// leaves the work to the owner.
	AttentionAutoMergeChecks = "Auto-merge checks failed"
	AttentionAutoMergeFailed = "Auto-merge failed"
	// The verification result of a code change says fail (stage 2).
	AttentionAutoMergeVerification = "Auto-merge verification failed"
	// Closing a finished task automatically failed.
	AttentionAutoCloseFailed = "Automatic close failed"
)

// How a session was started.
const (
	AgentTriggerManual   = "manual"
	AgentTriggerSchedule = "schedule"
)

// AgentKind tells a session working on a task from a project chat.
type AgentKind string

const (
	AgentKindTask AgentKind = "task"
	AgentKindChat AgentKind = "chat"
)

// AgentSession is one claude conversation: working on a task, or a chat about
// a project that has no task.
type AgentSession struct {
	ID             string     `json:"id"`
	TaskID         *string    `json:"task_id" doc:"The task of a task session; null for a chat"`
	SubjectTaskID  *string    `json:"subject_task_id" doc:"The task a chat asks about; null for a task session and for a plain project chat"`
	ProjectID      string     `json:"project_id" doc:"Empty for a help chat, which belongs to no project"`
	Help           bool       `json:"help" doc:"True for a help chat: a question about milepost itself, with no project"`
	Kind           AgentKind  `json:"kind" enum:"task,chat"`
	Title          string     `json:"title" doc:"The title of a chat; empty for a task session"`
	Done           bool       `json:"done" doc:"True when the owner marked the chat done; always false for a task session"`
	ConversationID string     `json:"conversation_id" doc:"The conversation ID of the backend's CLI (a Codex thread ID for backend codex, empty until the thread started)"`
	Backend        string     `json:"backend" enum:"claude,codex" doc:"The CLI that runs the session"`
	WorktreePath   string     `json:"worktree_path"`
	Branch         string     `json:"branch"`
	BaseCommit     string     `json:"base_commit"`
	Model          string     `json:"model"`
	Effort         string     `json:"effort"`
	PermissionMode string     `json:"permission_mode"`
	State          AgentState `json:"state"`
	StateDetail    string     `json:"state_detail"`
	HostPID        int        `json:"host_pid"`
	HostSeenAt     *time.Time `json:"host_seen_at"`
	Actor          string     `json:"actor"`
	Trigger        string     `json:"trigger" enum:"manual,schedule" doc:"Who started the session: the owner or the auto-start scheduler"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
	FinishedAt     *time.Time `json:"finished_at"`
	ResumeAt       *time.Time `json:"resume_at" doc:"When the server resumes the session after the usage limit or a failed sign-in, null when none is pending or auto resume is off"`
	ResumeKind     string     `json:"resume_kind" required:"false" enum:"usage_limit,sign_in," doc:"Why the session is waiting to resume: usage_limit or sign_in; empty when no resume is pending"`
	Attention      string     `json:"attention" doc:"Why milepost stopped reacting and waits for the owner: CI failing, Conflict, Auto-merge checks failed, Auto-merge failed or Automatic close failed; empty otherwise"`
	// RunnerID is empty while a start waits for a runner to take it.
	RunnerID string `json:"runner_id" required:"false" doc:"The runner the session is on: local for the server's own machine, empty while the start waits for a runner"`
	// Runner and RunnerWait are filled by the server when one session is read.
	Runner     string      `json:"runner,omitempty" required:"false" doc:"Name of that runner"`
	RunnerWait *RunnerWait `json:"runner_wait,omitempty" required:"false" doc:"Set while the start waits for a runner, or while the runner of a session that is not finished cannot be reached"`
	// RunnerRepoPath is where the repository is on a Remote Runner.
	RunnerRepoPath string `json:"-"`
	// HostMissed counts the heartbeats in a row of the session's Remote Runner
	// that did not name its host.
	HostMissed int `json:"-"`
	// PreviewURL is filled by the server from the worktree's preview and is
	// never stored.
	PreviewURL *string `json:"preview_url"`
}

// AgentAttention is one item the web client needs to notify the owner when an
// agent stops: the newest session that is not finished of a task, or a
// project chat.
type AgentAttention struct {
	SessionID string `json:"session_id"`
	// Kind is "task" for a task's session and "chat" for a project chat. A
	// chat has no display ID and its Title is the chat's title.
	Kind          string `json:"kind" enum:"task,chat"`
	DisplayID     string `json:"display_id"`
	ProjectPrefix string `json:"project_prefix"`
	Title         string `json:"title"`
	Badge         string `json:"badge" doc:"The task list's agent_state: working, needs_you, your_turn or failed"`
	// StartedAt is when the session was created, so a list of working
	// sessions can show how long each has run.
	StartedAt time.Time `json:"started_at"`
	Question  bool      `json:"question" doc:"Whether a needs_you session waits on an AskUserQuestion rather than a permission"`
	Reason    string    `json:"reason" doc:"Why milepost waits for the owner; empty otherwise"`
	// ResumeAt is when the server resumes the session after the usage limit,
	// null when none is pending or auto resume is off.
	ResumeAt *time.Time `json:"resume_at"`
	// ResumeKind is usage_limit or sign_in while ResumeAt is set.
	ResumeKind string `json:"resume_kind" required:"false" enum:"usage_limit,sign_in," doc:"Why the session is waiting to resume: usage_limit or sign_in; empty when no resume is pending"`
	// Resumed marks the event sent when the server resumed the session. It is
	// not part of the API.
	Resumed bool `json:"-"`
	// Deleted marks a notification about a task that was deleted, so there is
	// no task page to open. It is not part of the API.
	Deleted bool `json:"-"`
}

// AgentResumeCandidate is a session whose resume time has come.
type AgentResumeCandidate struct {
	SessionID string
	Task      DisplayID
	ResumeAt  time.Time
	Kind      string
	// Restart is true for a session that failed before claude's system/init:
	// there is no conversation to continue, so the resumer starts a new
	// session from the same inputs instead of sending a message.
	Restart bool
}

// AgentRestartInput is what a new session needs to redo the start of a failed
// one. The base branch is not kept with a session, so a restart is cut from
// origin/HEAD (or, for a scheduled start, from the prerequisite's branch as
// the scheduler picks it).
type AgentRestartInput struct {
	Actor, Backend, Model, Effort, PermissionMode, Prompt, Trigger string
	// Runner is the name of the runner the owner chose, empty when nobody did.
	Runner string
}

// Why a resume is pending. Sign-in retries have no reset time to wait for, so
// they run on a fixed interval and are bounded in time instead of by count.
const (
	ResumeKindUsageLimit = "usage_limit"
	ResumeKindSignIn     = "sign_in"
)

// AgentEvent is one stored line of a session's conversation. Source is
// "claude", "owner" or "host".
type AgentEvent struct {
	SessionID string          `json:"session_id"`
	Seq       int64           `json:"seq"`
	Source    string          `json:"source"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"created_at"`
}

// AgentEventRange selects events of a session by seq. After and Before are
// exclusive bounds (Before 0: none), Limit 0 or less means no limit. Latest
// picks the newest events of the range instead of the oldest, so a page can
// be read from the end. Results are ascending either way.
type AgentEventRange struct {
	After, Before int64
	Limit         int
	Latest        bool
}

// NewAgentSession holds the values chosen when a session is created.
type NewAgentSession struct {
	// Backend is AgentBackendClaude or AgentBackendCodex; empty means claude.
	Backend        string
	ConversationID string
	WorktreePath   string
	Branch         string
	BaseCommit     string
	Model          string
	Effort         string
	PermissionMode string
	// Prompt is the first message. The host sends it when it starts a new
	// conversation.
	Prompt string
	// PromptImages are the ids of the images sent with the prompt. They must
	// already be in the session's image directory when the host starts.
	PromptImages []string
	// Trigger is AgentTriggerManual or AgentTriggerSchedule; empty means manual.
	Trigger string
	// WaitsForRunner is set for a session on a Remote Runner: which one is not
	// known until a runner has made the worktree.
	WaitsForRunner bool
	// ChosenRunnerID is the runner the owner chose, empty when the project's
	// list decides.
	ChosenRunnerID string
	// PlannedRunnerID is the runner a session that waits for one is expected on.
	// It counts there until a runner has taken it.
	PlannedRunnerID string
	// WithinRunnerLimit refuses the start when its runner has no free slot. Set
	// for the starts nobody asked for at this moment.
	WithinRunnerLimit bool
}

// NewAgentChat holds the values chosen when a chat is created.
type NewAgentChat struct {
	// Backend is AgentBackendClaude or AgentBackendCodex; empty means claude.
	Backend        string
	ConversationID string
	Model          string
	Effort         string
	// Task is the display ID of the task the chat is about; empty for a plain
	// project chat.
	Task string
	// Prompt is the first message. The host sends it when it starts the
	// conversation, and the chat's title is cut from it.
	Prompt string
	// PromptImages are the ids of the images sent with the prompt.
	PromptImages []string
}

// AgentChat is one row of a project's chat list.
type AgentChat struct {
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Task      string     `json:"task,omitempty" doc:"Display ID of the task the chat asks about"`
	State     AgentState `json:"state"`
	Badge     string     `json:"badge" doc:"working, needs_you, your_turn or failed; empty for a done chat that would read your_turn; a stopped chat that is not done reads your_turn"`
	Done      bool       `json:"done"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at" doc:"When the chat was last active: its newest event, or created_at before the first"`
}

// AgentHostInfo is what a host needs to start claude for a session.
type AgentHostInfo struct {
	Backend        string   `json:"backend" enum:"claude,codex" doc:"The CLI the host runs"`
	Worktree       string   `json:"worktree"`
	ConversationID string   `json:"conversation_id"`
	Model          string   `json:"model"`
	Effort         string   `json:"effort"`
	PermissionMode string   `json:"permission_mode"`
	Resume         bool     `json:"resume" doc:"Resume the conversation instead of starting it"`
	Prompt         string   `json:"prompt" doc:"First message of a new conversation; empty on resume"`
	PromptImages   []string `json:"prompt_images,omitempty" doc:"Ids of the images sent with the prompt, in the session's image directory; empty on resume"`
	LastSeq        int64    `json:"last_seq" doc:"Highest stored event seq; the host numbers new events after it"`
	AddDirs        []string `json:"add_dirs,omitempty" doc:"Directories on the server claude may read besides its working directory: the repositories of the other projects in the map of a chat about a task"`
	// Kind is for the manager, which adds a chat's instructions; the host does
	// not need it.
	Kind AgentKind `json:"-"`
	// Help marks a help chat, which has no project; for the manager.
	Help bool `json:"-"`
	// The instructions appended to claude's system prompt and the tools it may
	// not use, both passed on every start and resume. A task session gets the
	// ask instruction and only the tool that restarts its own session as
	// disallowed. A chat also gets its rules
	// and the write tools it may not use.
	AppendSystemPrompt string   `json:"append_system_prompt" doc:"Text appended to claude's system prompt; the ask instruction, after the chat rules for a chat"`
	DisallowedTools    []string `json:"disallowed_tools" doc:"Tools claude may not use; a task session may not restart itself"`
	AllowedTools       []string `json:"allowed_tools" doc:"Tools claude may use without an approval card; empty for a task session"`
	// InjectPlugin is set by the server for task sessions only. A chat is
	// read-only and the plugin's MCP tools can write tasks.
	InjectPlugin bool `json:"inject_plugin" doc:"The host loads the embedded milepost plugin into claude (task sessions)"`
	// ReadOnly is set for a chat. Claude Code is kept from writing by
	// DisallowedTools, Codex by a read-only sandbox.
	ReadOnly bool `json:"read_only" doc:"The session may not write (chats); a Codex host runs it in a read-only sandbox"`
	// MilepostTools limits the milepost MCP tools a read-only Codex session may call.
	// Empty means ChatMilepostTools.
	MilepostTools []string `json:"milepost_tools,omitempty" doc:"milepost MCP tools a read-only Codex session may call; empty means the default chat list"`
	// Rewind is set for one host start only: the host resumes a conversation
	// cut back to before the owner's last message.
	Rewind *AgentRewind `json:"rewind,omitempty" doc:"Cut the resumed conversation back to before the owner's last message (claude only)"`
	// ResumeNote is set for one host start only, after the worktree of a
	// finished session was recreated.
	ResumeNote string `json:"resume_note,omitempty" doc:"Text the host puts before the first message it sends: the worktree was recreated at another branch"`
	// ProjectPrefix and InstructionPaths are what `milepost agent guard` needs of
	// the project. Only a host on a runner gets them. It keeps them beside its
	// session token for the time the server is away.
	ProjectPrefix    string   `json:"project_prefix,omitempty" doc:"Prefix of the session's project; only for a host on a runner"`
	InstructionPaths []string `json:"instruction_paths,omitempty" doc:"The project's own agent instruction paths; only for a host on a runner, empty means the default list"`
	// HostToken is new on every fetch. The host sends it with each later
	// request, and the server refuses a token that another host has replaced.
	HostToken string `json:"host_token" doc:"Identifies this host; send it as X-Milepost-Host-Token. A newer host's token replaces it"`
}

// AgentRewind tells a host how to cut the conversation it resumes. The UUIDs
// are the ones claude prints in its stream-json events.
type AgentRewind struct {
	ResumeAt       string `json:"resume_at" doc:"UUID of the last conversation entry to keep"`
	DropsTurn      string `json:"drops_turn" doc:"UUID of the owner prompt that starts the discarded turn"`
	RestoreFilesTo string `json:"restore_files_to,omitempty" doc:"When set, the worktree files are restored to their state at this prompt UUID first"`
}

// AgentRewindPoint is where the owner's last message sits in a session's
// stored events.
type AgentRewindPoint struct {
	// OwnerSeq is the seq of the owner's message event. Events from it on are
	// what a rewind hides.
	OwnerSeq int64
	// PromptUUID is the UUID claude gave the message when it replayed it.
	PromptUUID string
	// ResumeAt is the UUID of the conversation entry before the message.
	ResumeAt string
}

// AgentOpenRewind is the newest host/rewind event that was not called off by a
// host/rewind_failed event, and how far the host it started has got.
type AgentOpenRewind struct {
	Seq int64
	// Started is true once a host/start event follows the marker.
	Started bool
	// Inited is true once claude's system/init follows it: claude took the cut.
	Inited bool
}

// AgentCommand is an instruction for a session's host. Kind is "message",
// "answer", "interrupt", "shell" or "stop". Line is written to claude's stdin
// as is. It is empty for "stop" and {"command": ...} for "shell", which the
// host runs in the worktree instead of writing it to claude.
type AgentCommand struct {
	ID   string          `json:"id"`
	Kind string          `json:"kind" enum:"message,answer,interrupt,shell,stop"`
	Line json.RawMessage `json:"line,omitempty"`
}

// AgentSessionUpdate changes the fields that are set. HostSeenAt and
// FinishedAt are set to the given time.
type AgentSessionUpdate struct {
	State        *AgentState
	StateDetail  *string
	HostPID      *int
	HostSeenAt   *time.Time
	WorktreePath *string
	Branch       *string
	BaseCommit   *string
	FinishedAt   *time.Time
	// RunnerID also stores the path of the repository on that runner.
	RunnerID *string
	// ClearFinishedAt sets finished_at back to null (a continued session).
	ClearFinishedAt bool
	// RetrySignIn schedules a restart of a task session that failed to start
	// because the backend is not signed in (resume_kind sign_in). It applies
	// only together with State failed, only to a task session, and only while
	// auto resume is on.
	RetrySignIn bool
}

// RateLimitWindow is how much of one plan window (Claude or Codex) has been used.
type RateLimitWindow struct {
	Utilization float64   `json:"utilization" doc:"Fraction of the window used, 0.08 = 8%"`
	ResetsAt    time.Time `json:"resets_at"`
	Status      string    `json:"status"`
}

// AgentRateLimit is the newest plan usage an agent session of one backend reported. All
// fields are nil until a session has reported one.
type AgentRateLimit struct {
	ReceivedAt *time.Time       `json:"received_at"`
	FiveHour   *RateLimitWindow `json:"five_hour"`
	SevenDay   *RateLimitWindow `json:"seven_day"`
}

// TransformSchema declares the windows nullable. Huma leaves a pointer to a
// struct as a bare $ref, so the generated TypeScript would not allow the null
// the API returns.
func (AgentRateLimit) TransformSchema(r huma.Registry, s *huma.Schema) *huma.Schema {
	target := s
	if s.Ref != "" {
		target = r.SchemaFromRef(s.Ref)
	}
	for _, k := range []string{"five_hour", "seven_day"} {
		if p := target.Properties[k]; p != nil && p.Ref != "" {
			target.Properties[k] = &huma.Schema{OneOf: []*huma.Schema{p, {Type: "null"}}}
		}
	}
	return s
}

// Kinds of RunningWork.
const (
	WorkAgentSession   = "agent_session"
	WorkAgentJob       = "agent_job"
	WorkRefine         = "refine"
	WorkRelationScan   = "relation_scan"
	WorkRefineAnalysis = "refine_analysis"
	WorkInboxSort      = "inbox_sort"
)

// RunningWork is one thing a server restart would interrupt.
type RunningWork struct {
	Kind string `json:"kind" enum:"agent_session,agent_job,refine,relation_scan,refine_analysis,inbox_sort"`
	// TaskID is the display ID of the task, empty for a chat or an analysis.
	TaskID string `json:"task_id"`
	// Detail names what runs: the task or chat title, or the project prefix of
	// an analysis.
	Detail string `json:"detail"`
}
