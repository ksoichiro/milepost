package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

const (
	agentTokenReason      = "Agent sessions require a server token"
	agentUnconfigured     = "Agent sessions are not configured"
	defaultPollWait       = 25 * time.Second
	maxPollWait           = 60 * time.Second
	agentEventsBodyLimit  = 2 * stream.MaxLine
	agentSessionsBasePath = "/api/v1/agent-sessions/{sid}"
)

// agentGate returns the manager, or the error that keeps agent endpoints
// off. The token check comes first: these endpoints run
// commands on the machine. Stub mode never runs a real agent, so previews
// without a token may use it.
func (s *server) agentGate() (*agent.Manager, error) {
	if !s.agentStub && !s.hasToken {
		return nil, huma.NewError(http.StatusForbidden, agentTokenReason)
	}
	if s.agent == nil {
		return nil, huma.Error503ServiceUnavailable(agentUnconfigured)
	}
	return s.agent, nil
}

// hostErr maps the error of a host's token check: a replaced host gets 409,
// which tells it to stop.
func hostErr(err error) error {
	if errors.Is(err, agent.ErrHostReplaced) {
		return huma.Error409Conflict(err.Error())
	}
	return mapErr(err)
}

type agentSessionInput struct {
	SID string `path:"sid" doc:"Agent session ID"`
}

type agentRestartInput struct {
	SID string `path:"sid" doc:"Agent session ID"`
	// A pointer makes the body optional: an empty body means after_turn false.
	Body *struct {
		AfterTurn bool `json:"after_turn,omitempty" doc:"Wait for the current turn to end instead of requiring an idle session"`
	}
}

type agentHostInfoInput struct {
	SID      string `path:"sid" doc:"Agent session ID"`
	SpoolSeq int64  `query:"spool_seq" minimum:"0" doc:"Highest event seq in the host's spool; the server numbers its own events after it"`
}

type agentHostInfoOutput struct{ Body *model.AgentHostInfo }

type agentEventUpload struct {
	Seq     int64           `json:"seq" minimum:"1"`
	Source  string          `json:"source" enum:"claude,owner,host"`
	Type    string          `json:"type" minLength:"1"`
	Payload json.RawMessage `json:"payload"`
}

type agentEventsInput struct {
	SID       string `path:"sid" doc:"Agent session ID"`
	HostToken string `header:"X-Milepost-Host-Token" doc:"The host_token from the host's start parameters; a host that was replaced gets 409"`
	Body      struct {
		Events []agentEventUpload `json:"events"`
	}
}

type agentEventsOutput struct {
	Body struct {
		Inserted int `json:"inserted" doc:"Events the server had not stored yet"`
	}
}

type agentPollInput struct {
	SID       string `path:"sid" doc:"Agent session ID"`
	HostToken string `header:"X-Milepost-Host-Token" doc:"The host_token from the host's start parameters; a host that was replaced gets 409"`
	Protocol  int    `header:"X-Milepost-Host-Protocol" doc:"The runner protocol the host speaks; a host from before this header sends none"`
	Wait      string `query:"wait" doc:"How long to wait for a command, as a Go duration (at most 60s; default 25s)"`
}

type agentPollOutput struct {
	Body struct {
		Commands []model.AgentCommand `json:"commands"`
	}
}

type agentAckInput struct {
	SID       string `path:"sid" doc:"Agent session ID"`
	HostToken string `header:"X-Milepost-Host-Token" doc:"The host_token from the host's start parameters; a host that was replaced gets 409"`
	CID       string `path:"cid" doc:"Command ID"`
}

type agentFailInput struct {
	SID       string `path:"sid" doc:"Agent session ID"`
	HostToken string `header:"X-Milepost-Host-Token" doc:"The host_token from the host's start parameters; a host that was replaced gets 409"`
	CID       string `path:"cid" doc:"Command ID"`
	Body      struct {
		Reason string `json:"reason" maxLength:"1000" doc:"Why the host could not carry out the command"`
	}
}

func (s *server) registerAgentHost(api huma.API) {
	tags := []string{"agent-host"}

	huma.Register(api, huma.Operation{OperationID: "get-agent-host-info", Method: http.MethodGet,
		Path: agentSessionsBasePath + "/host", Summary: "Start parameters for a session's host process", Tags: tags},
		func(ctx context.Context, in *agentHostInfoInput) (*agentHostInfoOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if in.SpoolSeq > 0 {
				if err := s.st.SetAgentSpoolSeq(ctx, in.SID, in.SpoolSeq); err != nil {
					return nil, mapErr(err)
				}
			}
			// Read first: HostInfo hands some of its answer out only once.
			var project *model.Project
			if _, ok := ctx.Value(runnerSessionKey{}).(store.RunnerSession); ok {
				if project, err = s.st.AgentSessionProject(ctx, in.SID); err != nil {
					return nil, mapErr(err)
				}
			}
			info, err := m.HostInfo(ctx, in.SID)
			if err != nil {
				return nil, mapErr(err)
			}
			if project != nil {
				info.ProjectPrefix, info.InstructionPaths = project.Prefix, project.InstructionPaths
			}
			return &agentHostInfoOutput{Body: info}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "post-agent-events", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/events", Summary: "Upload events from a session's host", Tags: tags,
		// A batch may hold one claude line of up to stream.MaxLine bytes.
		MaxBodyBytes: agentEventsBodyLimit},
		func(ctx context.Context, in *agentEventsInput) (*agentEventsOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.CheckHost(ctx, in.SID, in.HostToken); err != nil {
				return nil, hostErr(err)
			}
			evs := make([]model.AgentEvent, len(in.Body.Events))
			for i, e := range in.Body.Events {
				evs[i] = model.AgentEvent{Seq: e.Seq, Source: e.Source, Type: e.Type, Payload: e.Payload}
			}
			n, err := m.AppendEvents(ctx, in.SID, evs)
			if err != nil {
				return nil, mapErr(err)
			}
			out := &agentEventsOutput{}
			out.Body.Inserted = n
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "poll-agent-commands", Method: http.MethodGet,
		Path: agentSessionsBasePath + "/commands", Summary: "Wait for commands for a session's host", Tags: tags,
		Description: "Answers 410 when the session is finished; the host then stops claude."},
		func(ctx context.Context, in *agentPollInput) (*agentPollOutput, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.CheckHost(ctx, in.SID, in.HostToken); err != nil {
				return nil, hostErr(err)
			}
			wait := defaultPollWait
			if in.Wait != "" {
				if wait, err = time.ParseDuration(in.Wait); err != nil || wait < 0 || wait > maxPollWait {
					return nil, huma.Error422UnprocessableEntity("wait must be a duration between 0s and 60s")
				}
			}
			s.hostProtocols.Store(in.SID, in.Protocol)
			cmds, err := m.PollCommands(ctx, in.SID, wait)
			// A newer host may have claimed the session while this poll
			// waited. The commands it just took are failed so their senders
			// hear it now and can resend, instead of waiting for an ack that
			// a replaced host's claude never gets to write.
			if err == nil && len(cmds) > 0 {
				if herr := m.CheckHost(ctx, in.SID, in.HostToken); herr != nil {
					for _, c := range cmds {
						_ = m.FailCommand(in.SID, c.ID, "the agent host was replaced; send it again")
					}
					return nil, hostErr(herr)
				}
			}
			if errors.Is(err, agent.ErrSessionFinished) {
				return nil, huma.NewError(http.StatusGone, err.Error())
			}
			if err != nil {
				return nil, mapErr(err)
			}
			out := &agentPollOutput{}
			out.Body.Commands = append([]model.AgentCommand{}, cmds...)
			return out, nil
		})

	huma.Register(api, huma.Operation{OperationID: "ack-agent-command", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/commands/{cid}/ack", Summary: "Confirm that the host wrote a command to claude",
		Tags: tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *agentAckInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.CheckHost(ctx, in.SID, in.HostToken); err != nil {
				return nil, hostErr(err)
			}
			if err := m.AckCommand(ctx, in.SID, in.CID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "fail-agent-command", Method: http.MethodPost,
		Path: agentSessionsBasePath + "/commands/{cid}/fail", Summary: "Report that the host could not carry out a command",
		Description: "The sender of the command gets the reason instead of waiting for a timeout.",
		Tags:        tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *agentFailInput) (*noContent, error) {
			m, err := s.agentGate()
			if err != nil {
				return nil, err
			}
			if err := m.CheckHost(ctx, in.SID, in.HostToken); err != nil {
				return nil, hostErr(err)
			}
			if err := m.FailCommand(in.SID, in.CID, in.Body.Reason); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}
