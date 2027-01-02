package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

type agentStatus struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason" doc:"Why agent sessions cannot be started; empty when available"`
	// Finishing runs gh and git but not claude, so it only needs the token.
	FinishAvailable bool `json:"finish_available" doc:"Whether Merge and finish can run; it needs the server token but not claude"`
}

type agentStatusOutput struct{ Body *agentStatus }

type agentAttentionOutput struct {
	Body struct {
		Items []model.AgentAttention `json:"items"`
	}
}

type agentRateLimitOutput struct{ Body model.AgentRateLimit }

type agentStartRequest struct {
	Prompt         string   `json:"prompt" doc:"First message to the agent; must not be blank"`
	Model          string   `json:"model,omitempty" doc:"Claude model; empty means the Claude Code default"`
	Effort         string   `json:"effort,omitempty" doc:"Effort level; empty means the model's default"`
	PermissionMode string   `json:"permission_mode,omitempty" doc:"Claude Code: auto, acceptEdits, manual or plan. Codex: workspace-write, read-only, auto-review or full-access. Empty means the backend's default"`
	Backend        string   `json:"backend,omitempty" doc:"claude or codex; empty means claude"`
	ImageIDs       []string `json:"image_ids,omitempty" maxItems:"5" doc:"Ids of images uploaded with upload-pending-image, sent with the prompt"`
	BaseBranch     string   `json:"base_branch,omitempty" doc:"A recorded branch of one of the task's blocks prerequisites in its project to start from; empty means the default branch"`
	Runner         string   `json:"runner,omitempty" doc:"Name of a runner of the project's list to start on, even while it is offline; empty means the first one that is online"`
}

type agentStartInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  agentStartRequest
}

type agentSessionOutput struct{ Body *model.AgentSession }

type reviewPromptInput struct {
	ID  string `path:"id" doc:"Task display ID"`
	SID string `path:"sid" doc:"Agent session ID"`
}

type reviewPromptOutput struct {
	Body struct {
		Prompt string `json:"prompt"`
	}
}

type chatStartRequest struct {
	Prompt   string   `json:"prompt" doc:"First message to the agent; must not be blank"`
	Model    string   `json:"model,omitempty" doc:"Claude model; empty means the Claude Code default"`
	Effort   string   `json:"effort,omitempty" doc:"Effort level; empty means the model's default"`
	Backend  string   `json:"backend,omitempty" doc:"claude or codex; empty means claude"`
	Task     string   `json:"task,omitempty" doc:"Display ID of a task of this project the chat asks about; the chat then starts after a git fetch and carries instructions for checking the task"`
	ImageIDs []string `json:"image_ids,omitempty" maxItems:"5" doc:"Ids of images uploaded with upload-pending-image, sent with the prompt"`
}

type chatStartInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   chatStartRequest
}

type helpChatStartInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Body  struct {
		Prompt  string `json:"prompt" doc:"The first question; must not be blank"`
		Model   string `json:"model,omitempty" doc:"Model to use; empty means the backend's default"`
		Effort  string `json:"effort,omitempty" doc:"Reasoning effort; empty means the backend's default"`
		Backend string `json:"backend,omitempty" doc:"claude or codex; empty means claude"`
	}
}

type chatListInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Task   string `query:"task" doc:"Only the chats about this task (display ID); an unknown one gives an empty list"`
	Q      string `query:"q" doc:"Only the chats whose title, task ID or conversation text contains this text (case-insensitive)"`
}

type helpChatListInput struct {
	Q string `query:"q" doc:"Only the chats whose title or conversation text contains this text (case-insensitive)"`
}

type chatListOutput struct {
	Body struct {
		Items []model.AgentChat `json:"items"`
	}
}

type chatRenameInput struct {
	SID  string `path:"sid" doc:"Agent session ID of a chat"`
	Body struct {
		Title *string `json:"title,omitempty" doc:"The chat's new title; must not be blank"`
		Done  *bool   `json:"done,omitempty" doc:"True marks the chat done (it stops showing Your turn and its idle agent is stopped), false reopens it"`
	}
}

type agentMessageInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	SID   string `path:"sid" doc:"Agent session ID"`
	Body  struct {
		Text     string   `json:"text,omitempty" doc:"The message to the agent; may be empty when image_ids is not"`
		ImageIDs []string `json:"image_ids,omitempty" maxItems:"5" doc:"Ids of images uploaded to this session, shown to the agent with the text"`
	}
}

type agentMessagesOutput struct {
	Body struct {
		Messages []model.AgentMessage `json:"messages" nullable:"false"`
	}
}

type agentWithdrawInput struct {
	SID     string `path:"sid"`
	Message string `path:"message" doc:"Message ID"`
}

type agentShellInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	SID   string `path:"sid" doc:"Agent session ID"`
	Body  struct {
		Command string `json:"command" minLength:"1" maxLength:"4000" doc:"The shell command to run in the session's worktree"`
	}
}

type agentRewindInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	SID   string `path:"sid" doc:"Agent session ID"`
	Body  struct {
		Text         string   `json:"text,omitempty" doc:"The message that replaces the owner's last one; may be empty when image_ids is not"`
		ImageIDs     []string `json:"image_ids,omitempty" maxItems:"5" doc:"Ids of images uploaded to this session, shown to the agent with the text"`
		RestoreFiles bool     `json:"restore_files,omitempty" doc:"Also put the worktree files back to their state before the replaced message"`
	}
}

// agentImageUploadLimit leaves room for a 3.5 MB image plus a little slack, so
// an oversize image gets the clear 422 from the images package and not a bare
// 413 from the body limit.
const agentImageUploadLimit = 4 << 20

type agentImageUploadInput struct {
	Actor   string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	SID     string `path:"sid" doc:"Agent session ID"`
	RawBody []byte
}

type agentImageInfo struct {
	ID        string `json:"id" doc:"Image id; pass it in image_ids of a message"`
	MediaType string `json:"media_type"`
	Size      int    `json:"size" doc:"Bytes"`
}

type agentImageUploadOutput struct{ Body agentImageInfo }

type pendingImageUploadInput struct {
	Actor   string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix  string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	RawBody []byte
}

type agentImageInput struct {
	SID string `path:"sid" doc:"Agent session ID"`
	ID  string `path:"id" doc:"Image id"`
}

type agentImageOutput struct {
	ContentType  string `header:"Content-Type"`
	CacheControl string `header:"Cache-Control"`
	// The bytes come from an agent or an upload, so the browser must not guess
	// a type (for example HTML) for them.
	NoSniff string `header:"X-Content-Type-Options"`
	Body    []byte
}

type agentAnswerInput struct {
	SID  string `path:"sid" doc:"Agent session ID"`
	Body struct {
		RequestID    string          `json:"request_id" minLength:"1" doc:"request_id of the permission or question event"`
		Behavior     string          `json:"behavior" enum:"allow,deny"`
		UpdatedInput json.RawMessage `json:"updated_input,omitempty" doc:"For allow: the tool input to use, with the answers of a question"`
		Message      string          `json:"message,omitempty" doc:"For deny: why"`
	}
}

type agentListEventsInput struct {
	SID    string `path:"sid" doc:"Agent session ID"`
	After  int64  `query:"after" minimum:"0" doc:"Only events with a greater seq"`
	Before int64  `query:"before" minimum:"0" doc:"Only events with a smaller seq (0: no bound)"`
	Latest bool   `query:"latest" doc:"Return the newest events of the range instead of the oldest, still in ascending seq order"`
	Limit  int    `query:"limit" minimum:"0" maximum:"5000" doc:"At most this many events (default 500)"`
}

type agentListEventsOutput struct {
	Body struct {
		Events []model.AgentEvent `json:"events"`
	}
}

type finishCandidatesInput struct {
	ID string `path:"id" doc:"Task display ID (case-insensitive)"`
}

type finishCandidatesOutput struct {
	Body struct {
		Candidates []agent.PRStatus `json:"candidates"`
	}
}

type autoCloseOutput struct {
	Body agent.AutoClose
}

type finishInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  struct {
		Merge                     []string `json:"merge" nullable:"false" doc:"URLs of the pull requests to merge; each must be one of the finish candidates. Empty finishes without merging"`
		Status                    string   `json:"status,omitempty" doc:"Name of a status of the task's project to move the task to. Defaults to the project's first done status. The task's current status leaves it as is"`
		MergeMethod               string   `json:"merge_method,omitempty" enum:",merge,squash,rebase" doc:"How to merge the pull requests. Defaults to the project's merge method, then the server-wide one, then merge"`
		ConfirmInstructionChanges bool     `json:"confirm_instruction_changes,omitempty" doc:"Required to merge a candidate whose instruction_files is not empty: the owner saw which files change what agents are told or allowed to do"`
	}
}

type finishOutput struct{ Body *model.AgentJob }

type startAcceptedOutput struct{ Body *agent.StartAccepted }

type mergeInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  struct {
		Merge                     []string `json:"merge" nullable:"false" minItems:"1" doc:"URLs of the pull requests to merge; each must be one of the finish candidates"`
		MergeMethod               string   `json:"merge_method,omitempty" enum:",merge,squash,rebase" doc:"How to merge the pull requests. Defaults to the project's merge method, then the server-wide one, then merge"`
		ConfirmInstructionChanges bool     `json:"confirm_instruction_changes,omitempty" doc:"Required to merge a candidate whose instruction_files is not empty: the owner saw which files change what agents are told or allowed to do"`
	}
}

type mergeOutput struct{ Body *agent.MergeResult }

// mergeFailure is the error body of a merge that failed after merging some
// pull requests, so the UI can say which are merged already.
type mergeFailure struct {
	huma.ErrorModel
	Merged []string `json:"merged" nullable:"false" doc:"Pull requests merged before the failure"`
}

type agentJobsInput struct {
	Task  string `query:"task" doc:"Only the jobs of this task (display ID)"`
	State string `query:"state" enum:"running,succeeded,failed" doc:"Only jobs in this state"`
	Limit int    `query:"limit" minimum:"1" maximum:"200" doc:"Most jobs to return; 50 when unset"`
}

type agentJobsOutput struct {
	Body struct {
		Items []model.AgentJob `json:"items"`
	}
}

type agentJobInput struct {
	ID string `path:"id" doc:"Agent job ID"`
}

type agentJobOutput struct{ Body *model.AgentJob }

type agentChangesOutput struct {
	Body struct {
		Changes []agent.Change `json:"changes"`
	}
}

type agentFilesOutput struct{ Body agent.WorktreeFiles }

type agentFileInput struct {
	SID  string `path:"sid" doc:"Agent session ID"`
	Path string `query:"path" required:"true" doc:"File path relative to the session's worktree"`
}

type agentFileOutput struct{ Body agent.FileContent }

const defaultEventsLimit = 500

// agentNotReachable is what the owner sees when no host took a command.
const agentNotReachable = "The agent is not reachable"

// mapAgentErr is mapErr that also maps a host that did not take a command.
func mapAgentErr(err error) error {
	if errors.Is(err, agent.ErrNotReachable) {
		return huma.Error503ServiceUnavailable(agentNotReachable)
	}
	var failed *agent.CommandFailedError
	if errors.As(err, &failed) {
		return huma.Error502BadGateway(failed.Reason)
	}
	return mapErr(err)
}

// agentUnavailable returns the reason agent sessions cannot be started, or "".
// The token check comes first: these endpoints run commands on the machine.
func (s *server) agentUnavailable() string {
	return AgentUnavailableReason(s.hasToken, s.agentStub, s.agent != nil, s.currentAgentReason())
}

// currentAgentReason is why agent sessions cannot start because of missing
// tools, from AgentReasonFunc when the caller can re-detect them.
func (s *server) currentAgentReason() string {
	if s.agentReasonFunc != nil {
		return s.agentReasonFunc()
	}
	return s.agentReason
}

// AgentUnavailableReason is the rule behind agentUnavailable, exported so the
// auto start scheduler built in the server command applies the same one.
func AgentUnavailableReason(hasToken, stub, managerConfigured bool, reason string) string {
	switch {
	case !stub && !hasToken:
		return agentTokenReason
	case !managerConfigured:
		return agentUnconfigured
	}
	return reason
}

func (s *server) registerAgent(api huma.API) {
	tags := []string{"agent-sessions"}
	if s.agent != nil {
		// Merged pull requests are usually no longer watched, so record their
		// new state now, also when a later step failed.
		s.agent.SetFinishHook(func(job model.AgentJob) {
			id, err := parseID(job.DisplayID)
			if err != nil {
				return
			}
			s.checkMergedSoon(context.Background(), id, job.Merged)
		})
	}

	s.registerWorktrees(api)

	huma.Register(api, huma.Operation{OperationID: "get-agent-status", Method: http.MethodGet,
		Path: "/api/v1/agent-sessions/status", Summary: "Report whether agent sessions can be started", Tags: tags},
		func(_ context.Context, _ *struct{}) (*agentStatusOutput, error) {
			reason := s.agentUnavailable()
			_, gateErr := s.agentGate()
			return &agentStatusOutput{Body: &agentStatus{Available: reason == "", Reason: reason, FinishAvailable: gateErr == nil}}, nil
		})

	// Read-only and without the token check, like a task's agent_state: it
	// tells the web client when to notify, not how to drive a session.
	huma.Register(api, huma.Operation{OperationID: "list-agent-attention", Method: http.MethodGet,
		Path: "/api/v1/agent-sessions/attention", Summary: "List each task's newest session that is not finished", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*agentAttentionOutput, error) {
			items, err := s.st.AgentAttention(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &agentAttentionOutput{}
			out.Body.Items = items
			return out, nil
		})

	// Read-only and without the agent gate, like /attention (the global bearer
	// token still applies): the web client shows the plan usage the sessions
	// last reported.
	huma.Register(api, huma.Operation{OperationID: "get-agent-rate-limit", Method: http.MethodGet,
		Path: "/api/v1/agent-sessions/rate-limit", Summary: "Get the newest plan usage an agent session of a backend reported", Tags: tags},
		func(ctx context.Context, in *struct {
			Backend  string `query:"backend" enum:"claude,codex" default:"claude" doc:"The CLI whose plan usage to return"`
			RunnerID string `query:"runner_id" default:"local" maxLength:"100" doc:"The runner whose account it is; local is the server's own machine"`
		}) (*agentRateLimitOutput, error) {
			// A revoked runner stays readable: its sessions still show their usage.
			if _, err := s.st.RunnerByID(ctx, in.RunnerID); err != nil {
				return nil, mapErr(err)
			}
			rl, err := s.st.LatestAgentRateLimit(ctx, in.RunnerID, in.Backend)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentRateLimitOutput{Body: rl}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "refresh-agent-rate-limit", Method: http.MethodPost,
		Path: "/api/v1/agent-sessions/rate-limit/refresh", Summary: "Read the current plan usage of a backend from its CLI", Tags: tags,
		Errors: []int{http.StatusNotFound, http.StatusBadGateway, http.StatusServiceUnavailable},
		Description: "Runs the CLI on the runner once (claude spends a little usage on a one-line prompt, codex spends none), stores " +
			"what it reports like a session's report and returns it, so a backend without a running session shows a current value. " +
			"Answers 503 when the runner cannot be asked now and 502 when its CLI gave no usage."},
		func(ctx context.Context, in *struct {
			Backend  string `query:"backend" enum:"claude,codex" default:"claude" doc:"The CLI whose plan usage to read"`
			RunnerID string `query:"runner_id" default:"local" maxLength:"100" doc:"The runner whose account it is; local is the server's own machine"`
		}) (*agentRateLimitOutput, error) {
			if in.RunnerID != model.LocalRunnerID {
				if err := s.probeRunnerUsage(ctx, in.RunnerID, in.Backend); err != nil {
					return nil, err
				}
			} else if err := s.probeOwnUsage(ctx, in.Backend); err != nil {
				return nil, err
			}
			rl, err := s.st.LatestAgentRateLimit(ctx, in.RunnerID, in.Backend)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentRateLimitOutput{Body: rl}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "start-agent-session", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/agent-sessions", Summary: "Start an agent session on a task", Tags: tags,
		DefaultStatus: http.StatusAccepted,
		Errors:        []int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity},
		Description: "Checks the request, answers 202 with the session (state starting) and a running start job, and " +
			"brings the session up in the background: creates a worktree, starts the host and waits for claude. " +
			"Read the job from GET /api/v1/agent-jobs/{id} for a failure."},
		func(ctx context.Context, in *agentStartInput) (*startAcceptedOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if reason := s.currentAgentReason(); reason != "" {
				return nil, huma.Error503ServiceUnavailable(reason)
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			acc, err := m.StartAsync(ctx, actorFrom(in.Actor), id, agent.StartInput{
				Prompt: in.Body.Prompt, Model: in.Body.Model, Effort: in.Body.Effort, PermissionMode: in.Body.PermissionMode,
				Backend: in.Body.Backend, BaseBranch: in.Body.BaseBranch, ImageIDs: in.Body.ImageIDs, Runner: in.Body.Runner})
			if err != nil {
				return nil, mapErr(err)
			}
			return &startAcceptedOutput{Body: acc}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "get-agent-session", Method: http.MethodGet,
		Path: agentSessionsBasePath, Summary: "Get an agent session", Tags: tags},
		func(ctx context.Context, in *agentSessionInput) (*agentSessionOutput, error) {
			if s.agent == nil {
				return nil, huma.Error503ServiceUnavailable(agentUnconfigured)
			}
			a, err := s.agent.Session(ctx, in.SID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentSessionOutput{Body: a}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "get-review-prompt", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}/agent-sessions/{sid}/review-prompt", Summary: "Prepare a review prompt for a task session", Tags: tags},
		func(ctx context.Context, in *reviewPromptInput) (*reviewPromptOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			prompt, err := m.ReviewPromptForSession(ctx, id, in.SID)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &reviewPromptOutput{}
			out.Body.Prompt = prompt
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "start-project-chat", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/chats", Summary: "Start a chat about a project", Tags: tags,
		Description: "Starts claude in the project's repository (an empty directory when the project has none), with no task and no worktree, and waits for it to come up. " +
			"Answers 502 with the reason when it does not.",
		Errors: []int{http.StatusBadGateway}},
		func(ctx context.Context, in *chatStartInput) (*agentSessionOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if reason := s.currentAgentReason(); reason != "" {
				return nil, huma.Error503ServiceUnavailable(reason)
			}
			a, err := m.StartChat(ctx, actorFrom(in.Actor), in.Prefix, agent.ChatInput{
				Prompt: in.Body.Prompt, Model: in.Body.Model, Effort: in.Body.Effort, Backend: in.Body.Backend, Task: in.Body.Task, ImageIDs: in.Body.ImageIDs})
			if errors.Is(err, agent.ErrStartFailed) {
				return nil, huma.Error502BadGateway(strings.TrimPrefix(err.Error(), agent.ErrStartFailed.Error()+": "))
			}
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentSessionOutput{Body: a}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "start-help-chat", Method: http.MethodPost,
		Path: "/api/v1/help-chats", Summary: "Start a chat that answers questions about milepost itself", Tags: tags,
		Description: "A help chat belongs to no project. It runs in an empty directory, may only read milepost's embedded documentation " +
			"and asks the owner for no approval. Answers 502 with the reason when the agent does not come up.",
		Errors: []int{http.StatusBadGateway}},
		func(ctx context.Context, in *helpChatStartInput) (*agentSessionOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if reason := s.currentAgentReason(); reason != "" {
				return nil, huma.Error503ServiceUnavailable(reason)
			}
			a, err := m.StartHelpChat(ctx, actorFrom(in.Actor), agent.ChatInput{
				Prompt: in.Body.Prompt, Model: in.Body.Model, Effort: in.Body.Effort, Backend: in.Body.Backend})
			if errors.Is(err, agent.ErrStartFailed) {
				return nil, huma.Error502BadGateway(strings.TrimPrefix(err.Error(), agent.ErrStartFailed.Error()+": "))
			}
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentSessionOutput{Body: a}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "list-help-chats", Method: http.MethodGet,
		Path: "/api/v1/help-chats", Summary: "List the help chats, the most recently active first", Tags: tags},
		func(ctx context.Context, in *helpChatListInput) (*chatListOutput, error) {
			items, err := s.st.SearchHelpChats(ctx, in.Q)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &chatListOutput{}
			out.Body.Items = items
			return out, nil
		})

	// Read-only and without the agent gate, like the other reads.
	huma.Register(api, huma.Operation{OperationID: "list-project-chats", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/chats", Summary: "List the chats of a project, the most recently active first", Tags: tags},
		func(ctx context.Context, in *chatListInput) (*chatListOutput, error) {
			var items []model.AgentChat
			var err error
			if in.Q != "" && in.Task == "" {
				items, err = s.st.SearchAgentChats(ctx, in.Prefix, in.Q)
			} else {
				items, err = s.st.ListAgentChats(ctx, in.Prefix, in.Task)
			}
			if err != nil {
				return nil, mapErr(err)
			}
			out := &chatListOutput{}
			out.Body.Items = items
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "rename-agent-chat", Method: http.MethodPatch,
		Path: agentSessionsBasePath, Summary: "Rename a chat or mark it done", Tags: tags,
		Description: "Sets the title and/or done. Answers 422 for a session of a task or when neither is given."},
		func(ctx context.Context, in *chatRenameInput) (*agentSessionOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if in.Body.Title == nil && in.Body.Done == nil {
				return nil, huma.Error422UnprocessableEntity("give a title or done")
			}
			if in.Body.Title != nil {
				if err := s.st.RenameAgentChat(ctx, in.SID, *in.Body.Title); err != nil {
					return nil, mapErr(err)
				}
			}
			if in.Body.Done != nil {
				if err := m.SetChatDone(ctx, in.SID, *in.Body.Done); err != nil {
					return nil, mapErr(err)
				}
			}
			a, err := m.Session(ctx, in.SID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentSessionOutput{Body: a}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "delete-agent-chat", Method: http.MethodDelete,
		Path: agentSessionsBasePath, Summary: "Delete a chat", Tags: tags,
		Description:   "Stops the chat's host and removes the chat with its events. Answers 422 for a session of a task.",
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *agentSessionInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.DeleteChat(ctx, in.SID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "send-agent-message", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/messages", Summary: "Send a message to the agent", Tags: tags,
		Description: "Starts a host that resumes the conversation when the session has none. " +
			"Answers 503 when the agent does not take the message in time. A message to a session on a Remote Runner " +
			"is delivered at once while its host can be reached, even when the runner is offline. " +
			"Otherwise it is kept and delivered when the host or the runner is back.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusServiceUnavailable}},
		func(ctx context.Context, in *agentMessageInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			// Only the owner's message through the API clears the mark. Manager.Send
			// is also used by milepost's own reactions, which must not.
			if err := s.st.ClearAgentAttention(ctx, in.SID); err != nil {
				return nil, mapAgentErr(err)
			}
			if err := m.Send(ctx, in.SID, in.Body.Text, in.Body.ImageIDs); err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "list-agent-messages", Method: http.MethodGet,
		Path: agentSessionsBasePath + "/messages", Summary: "List the messages that wait to be delivered", Tags: tags,
		Description: "Messages to a session on a Remote Runner that the agent has not taken yet, oldest first."},
		func(ctx context.Context, in *agentSessionInput) (*agentMessagesOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			msgs, err := m.Messages(ctx, in.SID)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &agentMessagesOutput{}
			out.Body.Messages = append([]model.AgentMessage{}, msgs...)
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "withdraw-agent-message", Method: http.MethodDelete,
		Path: agentSessionsBasePath + "/messages/{message}", Summary: "Withdraw a message that waits to be delivered", Tags: tags,
		Description:   "Answers 409 when the agent is taking the message now, and 404 when it does not wait any more.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusConflict}},
		func(ctx context.Context, in *agentWithdrawInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.Withdraw(ctx, in.SID, in.Message); err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "run-agent-shell-command", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/shell", Summary: "Run a shell command in the session's worktree", Tags: tags,
		Description: "Starts a host that resumes the conversation when the session has none. Answers when the host " +
			"took the command; the output arrives as a host/shell event, and the agent sees it with the next message. " +
			"Answers 503 when the host does not take the command in time.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusServiceUnavailable}},
		func(ctx context.Context, in *agentShellInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.Shell(ctx, in.SID, in.Body.Command); err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "rewind-agent-session", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/rewind", Summary: "Replace the owner's last message and redo the conversation from there", Tags: tags,
		Description: "Cuts the conversation back to before the owner's last message and sends the given text in its place. " +
			"With restore_files the worktree files go back too, as far as Claude Code's file checkpoints cover them. " +
			"Answers 409 unless the session is idle or stopped, and 422 for a Codex session or when there is " +
			"no earlier part of the conversation to return to (the first message).",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusConflict, http.StatusServiceUnavailable}},
		func(ctx context.Context, in *agentRewindInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := s.st.ClearAgentAttention(ctx, in.SID); err != nil {
				return nil, mapAgentErr(err)
			}
			if err := m.Rewind(ctx, in.SID, in.Body.Text, in.Body.ImageIDs, in.Body.RestoreFiles); err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "upload-agent-image", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/images", Summary: "Upload an image to attach to a message", Tags: tags,
		Description: "The body is the image itself (PNG, JPEG, GIF or WebP, up to 3.5 MB). The type is detected " +
			"from the bytes, whatever Content-Type says.",
		RequestBody: &huma.RequestBody{Content: map[string]*huma.MediaType{
			"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}},
		MaxBodyBytes: agentImageUploadLimit},
		func(_ context.Context, in *agentImageUploadInput) (*agentImageUploadOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			info, err := m.SaveImage(in.SID, in.RawBody)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentImageUploadOutput{Body: agentImageInfo{ID: info.ID, MediaType: info.MediaType, Size: info.Size}}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "upload-pending-image", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/chat-images", Summary: "Upload an image to attach to a first prompt", Tags: tags,
		Description: "For a chat or a task session that does not exist yet. The body is the image itself (PNG, JPEG, " +
			"GIF or WebP, up to 3.5 MB). Pass the id in image_ids when starting; an image that is not sent within " +
			"an hour is removed.",
		RequestBody: &huma.RequestBody{Content: map[string]*huma.MediaType{
			"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}},
		MaxBodyBytes: agentImageUploadLimit},
		func(ctx context.Context, in *pendingImageUploadInput) (*agentImageUploadOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			info, err := m.SavePendingImage(ctx, in.Prefix, in.RawBody)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentImageUploadOutput{Body: agentImageInfo{ID: info.ID, MediaType: info.MediaType, Size: info.Size}}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "get-agent-image", Method: http.MethodGet,
		Path: agentSessionsBasePath + "/images/{id}", Summary: "An image attached to a message", Tags: tags,
		Responses: map[string]*huma.Response{"200": {Description: "The image", Content: map[string]*huma.MediaType{
			"image/*": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}}},
		func(_ context.Context, in *agentImageInput) (*agentImageOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			data, mediaType, err := m.OpenImage(in.SID, in.ID)
			if err != nil {
				return nil, mapErr(err)
			}
			// The id is a content hash, so the bytes behind it never change.
			return &agentImageOutput{ContentType: mediaType, CacheControl: "private, max-age=31536000, immutable", NoSniff: "nosniff", Body: data}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "answer-agent-request", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/answers", Summary: "Answer a permission or question request", Tags: tags,
		Description:   "Answers 409 when the request was answered already.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusConflict, http.StatusServiceUnavailable}},
		func(ctx context.Context, in *agentAnswerInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := s.st.ClearAgentAttention(ctx, in.SID); err != nil {
				return nil, mapAgentErr(err)
			}
			err = m.Answer(ctx, in.SID, in.Body.RequestID, stream.Answer{
				Behavior: in.Body.Behavior, UpdatedInput: in.Body.UpdatedInput, Message: in.Body.Message})
			if err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "interrupt-agent-session", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/interrupt", Summary: "Interrupt the agent's current turn", Tags: tags,
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusServiceUnavailable}},
		func(ctx context.Context, in *agentSessionInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.Interrupt(ctx, in.SID); err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "restart-agent-session", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/restart", Summary: "Restart the agent so it reads its settings again", Tags: tags,
		Description: "Stops the host of an idle session and starts a new one that resumes the conversation. " +
			"Answers 409 unless the session is idle. With after_turn the restart waits for the current turn to end " +
			"instead, and any session that has a host is accepted.",
		DefaultStatus: http.StatusNoContent, Errors: []int{http.StatusConflict, http.StatusServiceUnavailable}},
		func(ctx context.Context, in *agentRestartInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if in.Body != nil && in.Body.AfterTurn {
				err = m.RestartAfterTurn(ctx, in.SID)
			} else {
				err = m.Restart(ctx, in.SID)
			}
			if err != nil {
				return nil, mapAgentErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "cancel-agent-auto-resume", Method: http.MethodDelete,
		Path: agentSessionsBasePath + "/auto-resume", Summary: "Cancel the automatic resume of a session", Tags: tags,
		Description:   "Clears the resume time so the session stays stopped until the owner sends a message.",
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *agentSessionInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.CancelAutoResume(ctx, in.SID); err != nil {
				return nil, mapAgentErr(err)
			}
			m.Notify(in.SID)
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "list-finish-candidates", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}/finish-candidates", Summary: "List the open pull requests of a task's agent sessions", Tags: tags,
		Description: "Each has its check state from GitHub; one that cannot be merged says why."},
		func(ctx context.Context, in *finishCandidatesInput) (*finishCandidatesOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			c, err := m.FinishCandidates(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &finishCandidatesOutput{}
			out.Body.Candidates = c
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "get-task-auto-close", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}/auto-close", Summary: "Say whether a task would be closed automatically and why not", Tags: tags,
		Description: "Evaluates the conditions of the project setting auto_close_merged now, asking git and GitHub, and " +
			"changes nothing. With the setting off or for a closed task it answers enabled: false without asking them."},
		func(ctx context.Context, in *finishCandidatesInput) (*autoCloseOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			res, err := m.AutoClose(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			return &autoCloseOutput{Body: *res}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "finish-task-agent-sessions", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/finish", Summary: "Merge pull requests and finish a task's agent sessions", Tags: tags,
		DefaultStatus: http.StatusAccepted,
		Errors:        []int{http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity},
		Description: "Checks the request, answers 202 with the running job and finishes in the background: merges the " +
			"selected pull requests, moves the task to the chosen status (the first done status by default), stops the " +
			"hosts, removes the worktrees and finishes the sessions. Read the job from GET /api/v1/agent-jobs/{id} " +
			"for the outcome."},
		func(ctx context.Context, in *finishInput) (*finishOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			job, err := m.StartFinish(ctx, actorFrom(in.Actor), id, in.Body.Merge, in.Body.Status, in.Body.MergeMethod, confirmOpts(in.Body.ConfirmInstructionChanges)...)
			if err != nil {
				return nil, mapErr(err)
			}
			return &finishOutput{Body: job}, nil
		})

	// Read-only and without the token check, like a task's agent_state.
	huma.Register(api, huma.Operation{OperationID: "list-agent-jobs", Method: http.MethodGet,
		Path: "/api/v1/agent-jobs", Summary: "List background agent jobs, newest first", Tags: tags},
		func(ctx context.Context, in *agentJobsInput) (*agentJobsOutput, error) {
			f := model.AgentJobFilter{State: in.State, Limit: in.Limit}
			if in.Task != "" {
				id, err := parseID(in.Task)
				if err != nil {
					return nil, err
				}
				f.Task = &id
			}
			items, err := s.st.ListAgentJobs(ctx, f)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &agentJobsOutput{}
			out.Body.Items = items
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "get-agent-job", Method: http.MethodGet,
		Path: "/api/v1/agent-jobs/{id}", Summary: "Get one background agent job", Tags: tags},
		func(ctx context.Context, in *agentJobInput) (*agentJobOutput, error) {
			j, err := s.st.GetAgentJob(ctx, in.ID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentJobOutput{Body: j}, nil
		})

	schemas := api.OpenAPI().Components.Schemas
	errSchema := schemas.Schema(reflect.TypeFor[huma.ErrorModel](), true, "")
	failureSchema := schemas.Schema(reflect.TypeFor[mergeFailure](), true, "")
	const problemJSON = "application/problem+json"

	huma.Register(api, huma.Operation{OperationID: "merge-task-agent-pull-requests", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/merge", Summary: "Merge pull requests of a task's agent sessions without finishing", Tags: tags,
		Description: "Merges the selected pull requests and nothing else: the sessions, their worktrees and the task's status " +
			"stay as they are. Answers 502 with the reason and the pull requests merged so far when a merge fails.",
		// Declared by hand so the 500 and 502 schemas show merged.
		Responses: map[string]*huma.Response{
			"404": {Description: "Not found",
				Content: map[string]*huma.MediaType{problemJSON: {Schema: errSchema}}},
			"409": {Description: "Conflict",
				Content: map[string]*huma.MediaType{problemJSON: {Schema: errSchema}}},
			"422": {Description: "Empty list, or a pull request that is not a candidate",
				Content: map[string]*huma.MediaType{problemJSON: {Schema: errSchema}}},
			"500": {Description: "Pull requests were merged, but the merge could not be recorded on the task",
				Content: map[string]*huma.MediaType{problemJSON: {Schema: failureSchema}}},
			"502": {Description: "A merge failed",
				Content: map[string]*huma.MediaType{problemJSON: {Schema: failureSchema}}},
			"default": {Description: "Error",
				Content: map[string]*huma.MediaType{problemJSON: {Schema: errSchema}}},
		}},
		func(ctx context.Context, in *mergeInput) (*mergeOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			res, err := m.Merge(ctx, actorFrom(in.Actor), id, in.Body.Merge, in.Body.MergeMethod, confirmOpts(in.Body.ConfirmInstructionChanges)...)
			var fe *agent.FinishError
			// Merged pull requests are usually no longer watched, so record
			// their new state now, also when a later step failed.
			switch {
			case errors.As(err, &fe):
				s.checkMergedSoon(ctx, id, fe.Merged)
			case err == nil:
				s.checkMergedSoon(ctx, id, res.Merged)
			}
			if errors.As(err, &fe) {
				status := http.StatusInternalServerError
				if errors.Is(err, agent.ErrMergeFailed) {
					status = http.StatusBadGateway
				}
				return nil, &mergeFailure{
					ErrorModel: huma.ErrorModel{Status: status, Title: http.StatusText(status), Detail: err.Error()},
					Merged:     fe.Merged,
				}
			}
			if err != nil {
				return nil, mapErr(err)
			}
			return &mergeOutput{Body: res}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "list-agent-changes", Method: http.MethodGet,
		Path: agentSessionsBasePath + "/changes", Summary: "List the files a session changed", Tags: tags,
		Description: "Files that differ from the session's base commit, committed or not, plus untracked files."},
		func(ctx context.Context, in *agentSessionInput) (*agentChangesOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			c, err := m.Changes(ctx, in.SID)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &agentChangesOutput{}
			out.Body.Changes = c
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "list-agent-files", Method: http.MethodGet,
		Path: agentSessionsBasePath + "/files", Summary: "List every file of a session's worktree", Tags: tags,
		Description: "Tracked files and untracked ones that are not ignored, changed or not. " +
			"503 with the reason when the session's runner is away or too old to list them."},
		func(ctx context.Context, in *agentSessionInput) (*agentFilesOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			f, err := m.Files(ctx, in.SID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentFilesOutput{Body: f}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "get-agent-file", Method: http.MethodGet,
		Path: agentSessionsBasePath + "/file", Summary: "Read a file of a session's worktree", Tags: tags,
		Description: "Read only. The path is relative to the worktree and must stay inside it, links included. " +
			"A binary or oversize file comes back without content. 404 when the file or the worktree is gone."},
		func(ctx context.Context, in *agentFileInput) (*agentFileOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			f, err := m.ReadFile(ctx, in.SID, in.Path)
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentFileOutput{Body: f}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "list-agent-events", Method: http.MethodGet,
		Path: agentSessionsBasePath + "/events", Summary: "List a session's events", Tags: tags},
		func(ctx context.Context, in *agentListEventsInput) (*agentListEventsOutput, error) {
			if s.agent == nil {
				return nil, huma.Error503ServiceUnavailable(agentUnconfigured)
			}
			limit := in.Limit
			if limit <= 0 {
				limit = defaultEventsLimit
			}
			evs, err := s.agent.EventsRange(ctx, in.SID, model.AgentEventRange{After: in.After, Before: in.Before, Limit: limit, Latest: in.Latest})
			if err != nil {
				return nil, mapErr(err)
			}
			out := &agentListEventsOutput{}
			out.Body.Events = evs
			return out, nil
		})
}

// ssePing keeps proxies from closing a quiet stream.
const ssePing = 20 * time.Second

// registerAgentStream serves GET /api/v1/agent-sessions/{sid}/stream as
// Server-Sent Events. It is on the router, not in Huma, since Huma cannot
// stream, so it is not in the OpenAPI document.
func (s *server) registerAgentStream(r chi.Router) {
	r.Get(agentSessionsBasePath+"/stream", s.streamAgent)
}

func (s *server) streamAgent(w http.ResponseWriter, r *http.Request) {
	if s.agent == nil {
		writeProblem(w, http.StatusServiceUnavailable, "Service Unavailable", agentUnconfigured)
		return
	}
	sid := chi.URLParam(r, "sid")
	var after int64
	if v := r.URL.Query().Get("after"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			writeProblem(w, http.StatusUnprocessableEntity, "Unprocessable Entity", "after must be a non-negative integer")
			return
		}
		after = n
	}
	if _, err := s.agent.Session(r.Context(), sid); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeProblem(w, http.StatusNotFound, "Not Found", err.Error())
			return
		}
		writeProblem(w, http.StatusInternalServerError, "Internal Server Error", "internal server error")
		return
	}
	// Subscribe before the first read so no event falls between the two.
	wake, unsub := s.agent.Subscribe(sid)
	defer unsub()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	// nginx-style proxies buffer unless told otherwise.
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	frame := func(event string, v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte("event: " + event + "\ndata: " + string(b) + "\n\n")); err != nil {
			return err
		}
		return rc.Flush()
	}
	// push sends the events after the cursor, then the session.
	push := func() error {
		for {
			evs, err := s.agent.Events(r.Context(), sid, after, defaultEventsLimit)
			if err != nil {
				return err
			}
			if len(evs) == 0 {
				break
			}
			after = evs[len(evs)-1].Seq
			if err := frame("events", evs); err != nil {
				return err
			}
			if len(evs) < defaultEventsLimit {
				break
			}
		}
		a, err := s.agent.Session(r.Context(), sid)
		if err != nil {
			return err
		}
		return frame("session", a)
	}
	w.WriteHeader(http.StatusOK)
	if err := rc.Flush(); err != nil || push() != nil {
		return
	}
	tick := time.NewTicker(ssePing)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-wake:
			if push() != nil {
				return
			}
		case <-tick.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

// checkMergedSoon checks the task's pull requests that were just merged.
func (s *server) checkMergedSoon(ctx context.Context, id model.DisplayID, merged []string) {
	if s.prwatch == nil || len(merged) == 0 {
		return
	}
	d, err := s.st.GetTask(context.WithoutCancel(ctx), id)
	if err != nil {
		return
	}
	s.checkPullRequestsSoon(d, merged...)
}

// confirmOpts turns the request's confirmation flag into the manager option.
func confirmOpts(confirmed bool) []agent.MergeOption {
	if !confirmed {
		return nil
	}
	return []agent.MergeOption{agent.ConfirmInstructionChanges()}
}
