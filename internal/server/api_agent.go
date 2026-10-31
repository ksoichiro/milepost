package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/model"
)

type agentStatus struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason" doc:"Why agent sessions cannot be started; empty when available"`
}

type agentStatusOutput struct{ Body *agentStatus }

type agentStartRequest struct {
	Prompt         string `json:"prompt" doc:"First message to the agent; must not be blank"`
	Model          string `json:"model,omitempty" doc:"Claude model; empty means the Claude Code default"`
	Effort         string `json:"effort,omitempty" doc:"Effort level; empty means the model's default"`
	PermissionMode string `json:"permission_mode,omitempty" doc:"auto, acceptEdits, manual or plan; empty means the Claude Code default"`
}

type agentStartInput struct {
	Actor string `header:"X-Fuda-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  agentStartRequest
}

type agentSessionOutput struct{ Body *model.AgentSession }

// agentUnavailable returns the reason agent sessions cannot be started, or "".
// The token check comes first: these endpoints run commands on the machine.
func (s *server) agentUnavailable() string {
	switch {
	case !s.agentStub && !s.hasToken:
		return agentTokenReason
	case s.agent == nil:
		return agentUnconfigured
	}
	return s.agentReason
}

func (s *server) registerAgent(api huma.API) {
	tags := []string{"agent-sessions"}

	huma.Register(api, huma.Operation{OperationID: "get-agent-status", Method: http.MethodGet,
		Path: "/api/v1/agent-sessions/status", Summary: "Report whether agent sessions can be started", Tags: tags},
		func(_ context.Context, _ *struct{}) (*agentStatusOutput, error) {
			reason := s.agentUnavailable()
			return &agentStatusOutput{Body: &agentStatus{Available: reason == "", Reason: reason}}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "start-agent-session", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/agent-sessions", Summary: "Start an agent session on a task", Tags: tags,
		Description: "Creates a worktree, starts the session's host and waits for claude to come up. " +
			"Answers 502 with the reason when it does not.",
		Errors: []int{http.StatusBadGateway}},
		func(ctx context.Context, in *agentStartInput) (*agentSessionOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if s.agentReason != "" {
				return nil, huma.Error503ServiceUnavailable(s.agentReason)
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			a, err := m.Start(ctx, actorFrom(in.Actor), id, agent.StartInput{
				Prompt: in.Body.Prompt, Model: in.Body.Model, Effort: in.Body.Effort, PermissionMode: in.Body.PermissionMode})
			if errors.Is(err, agent.ErrStartFailed) {
				return nil, huma.Error502BadGateway(strings.TrimPrefix(err.Error(), agent.ErrStartFailed.Error()+": "))
			}
			if err != nil {
				return nil, mapErr(err)
			}
			return &agentSessionOutput{Body: a}, nil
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
}
