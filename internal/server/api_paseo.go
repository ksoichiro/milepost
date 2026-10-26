package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/paseo"
	"github.com/ksoichiro/fuda/internal/store"
)

const (
	paseoTokenReason   = "Starting agents requires a server token"
	paseoRecordFailure = "agent started, but the task was not updated"
	providersCacheTTL  = 10 * time.Minute
)

// paseoState is the server's Paseo runner plus the in-memory state around it:
// the provider cache and the set of tasks with a start in flight.
type paseoState struct {
	runner   paseo.Runner
	reason   string // why runner is nil
	hasToken bool

	mu        sync.Mutex
	providers []paseo.Provider
	fetchedAt time.Time
	starting  map[string]struct{}
}

func newPaseoState(r paseo.Runner, reason string, hasToken bool) *paseoState {
	if reason == "" {
		reason = "Paseo is not configured"
	}
	return &paseoState{runner: r, reason: reason, hasToken: hasToken, starting: map[string]struct{}{}}
}

// unavailable returns the status and reason that keep Paseo endpoints off,
// or 0 and "" when they are on. The token check comes first: these endpoints
// run commands on the host, so without a token nothing else matters.
func (p *paseoState) unavailable() (status int, reason string) {
	if !p.hasToken {
		return http.StatusForbidden, paseoTokenReason
	}
	if p.runner == nil {
		return http.StatusServiceUnavailable, p.reason
	}
	return 0, ""
}

// gate returns the runner, or the error that explains why it cannot be used.
func (p *paseoState) gate() (paseo.Runner, error) {
	if status, reason := p.unavailable(); status != 0 {
		return nil, huma.NewError(status, reason)
	}
	return p.runner, nil
}

func (p *paseoState) cachedProviders() []paseo.Provider {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.providers != nil && time.Since(p.fetchedAt) < providersCacheTTL {
		return p.providers
	}
	return nil
}

func (p *paseoState) storeProviders(list []paseo.Provider) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.providers, p.fetchedAt = list, time.Now()
}

// lock marks a start on taskID as in flight. It reports false when one already
// is, so a double click or two devices cannot start two agents at once.
func (p *paseoState) lock(taskID string) (unlock func(), ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, busy := p.starting[taskID]; busy {
		return nil, false
	}
	p.starting[taskID] = struct{}{}
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.starting, taskID)
	}, true
}

type paseoStatus struct {
	Available bool   `json:"available"`
	Reason    string `json:"reason" doc:"Why starting agents is unavailable; empty when available"`
}

type paseoStatusOutput struct{ Body *paseoStatus }

type paseoProvidersOutput struct{ Body []paseo.Provider }

type paseoStartRequest struct {
	Prompt   string `json:"prompt" doc:"First message to the agent; must not be blank"`
	Provider string `json:"provider,omitempty" doc:"Paseo provider ID; empty means Paseo's default"`
	Model    string `json:"model,omitempty" doc:"Model ID; empty means the provider's default"`
	Thinking string `json:"thinking,omitempty" doc:"Thinking option ID; empty means the model's default"`
	Mode     string `json:"mode,omitempty" doc:"Permission mode ID; empty means the provider's default"`
}

type paseoStartInput struct {
	Actor string `header:"X-Fuda-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  paseoStartRequest
}

type paseoStartResult struct {
	AgentID string            `json:"agent_id"`
	Task    *model.TaskDetail `json:"task"`
}

type paseoStartOutput struct{ Body *paseoStartResult }

type paseoOpenInput struct {
	AgentID string `path:"agent_id" doc:"Paseo agent ID"`
}

// paseoStartedError is the 500 returned when the agent started but recording
// it failed. It carries agent_id so the UI can say so instead of inviting a
// second start.
type paseoStartedError struct {
	huma.ErrorModel
	AgentID string `json:"agent_id" doc:"The agent that was started"`
}

func orDefault(s string) string {
	if s == "" {
		return "default"
	}
	return s
}

func (s *server) registerPaseo(api huma.API) {
	tags := []string{"paseo"}
	reg := api.OpenAPI().Components.Schemas
	errSchema := reg.Schema(reflect.TypeFor[huma.ErrorModel](), true, "")
	startedSchema := reg.Schema(reflect.TypeFor[paseoStartedError](), true, "")
	const problemJSON = "application/problem+json"

	huma.Register(api, huma.Operation{OperationID: "get-paseo-status", Method: http.MethodGet,
		Path: "/api/v1/paseo/status", Summary: "Report whether agents can be started in Paseo", Tags: tags},
		func(_ context.Context, _ *struct{}) (*paseoStatusOutput, error) {
			_, reason := s.paseo.unavailable()
			return &paseoStatusOutput{Body: &paseoStatus{Available: reason == "", Reason: reason}}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "paseo-providers", Method: http.MethodGet,
		Path: "/api/v1/paseo/providers", Summary: "List the available Paseo providers and models", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*paseoProvidersOutput, error) {
			r, err := s.paseo.gate()
			if err != nil {
				return nil, err
			}
			if list := s.paseo.cachedProviders(); list != nil {
				return &paseoProvidersOutput{Body: list}, nil
			}
			list, err := r.Providers(ctx)
			if err != nil {
				return nil, huma.Error503ServiceUnavailable(err.Error())
			}
			s.paseo.storeProviders(list)
			return &paseoProvidersOutput{Body: list}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "paseo-start", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/paseo-start", Summary: "Start a Paseo agent on a task", Tags: tags,
		// Declared by hand so the 500 schema shows agent_id; listing them in
		// Errors would make Huma overwrite 500 with the plain problem schema.
		Responses: map[string]*huma.Response{
			"500": {Description: "The agent started, but the task was not updated",
				Content: map[string]*huma.MediaType{problemJSON: {Schema: startedSchema}}},
			"default": {Description: "Error",
				Content: map[string]*huma.MediaType{problemJSON: {Schema: errSchema}}},
		}},
		func(ctx context.Context, in *paseoStartInput) (*paseoStartOutput, error) {
			r, err := s.paseo.gate()
			if err != nil {
				return nil, err
			}
			if strings.TrimSpace(in.Body.Prompt) == "" {
				return nil, huma.Error422UnprocessableEntity("prompt must not be blank")
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			d, p, err := s.st.StartableTask(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			repo := *p.RepoPath
			// The path was checked when it was saved, but the directory may have
			// moved since. This is a filesystem fact, not a store rule.
			if fi, err := os.Stat(repo); err != nil || !fi.IsDir() {
				return nil, mapErr(fmt.Errorf("%w: repository path %s is not a directory on the server", store.ErrInvalid, repo))
			}
			unlock, ok := s.paseo.lock(d.ID)
			if !ok {
				return nil, huma.Error409Conflict("an agent is already being started on " + d.DisplayID)
			}
			defer unlock()

			// Every Paseo-side failure is 502: the request was fine, Paseo was not.
			if err := r.EnsureProject(ctx, repo); err != nil {
				return nil, huma.Error502BadGateway(err.Error())
			}
			// From here on a client disconnect must not abort the start halfway:
			// once Paseo runs, the agent exists and has to be recorded.
			bg := context.WithoutCancel(ctx)
			agentID, err := r.Run(bg, paseo.RunInput{
				Cwd: repo, Title: d.DisplayID + " " + d.Title, Prompt: in.Body.Prompt,
				Labels:   map[string]string{"fuda_task": d.DisplayID},
				Provider: in.Body.Provider, Model: in.Body.Model, Thinking: in.Body.Thinking,
				Mode: in.Body.Mode,
			})
			if err != nil {
				return nil, huma.Error502BadGateway(err.Error())
			}
			// Cosmetic: the agent is running, so a failed rename only gets logged.
			if err := r.RenameWorkspace(bg, agentID, d.DisplayID+" "+d.Title); err != nil {
				slog.Warn("rename paseo workspace", "task", d.DisplayID, "agent_id", agentID, "err", err)
			}
			settings := fmt.Sprintf("%s / %s / %s", orDefault(in.Body.Provider), orDefault(in.Body.Model), orDefault(in.Body.Thinking))
			if in.Body.Mode != "" {
				settings += " / " + in.Body.Mode
			}
			comment := fmt.Sprintf("Started in Paseo: agent `%s` (%s), new worktree of `%s`.", agentID, settings, repo)
			t, err := s.st.RecordAgentStart(bg, actorFrom(in.Actor), id, comment)
			if err != nil {
				slog.Error("record agent start", "task", d.DisplayID, "agent_id", agentID, "err", err)
				return nil, &paseoStartedError{
					ErrorModel: huma.ErrorModel{Status: http.StatusInternalServerError,
						Title: http.StatusText(http.StatusInternalServerError), Detail: paseoRecordFailure},
					AgentID: agentID,
				}
			}
			return &paseoStartOutput{Body: &paseoStartResult{AgentID: agentID, Task: t}}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "paseo-open-agent", Method: http.MethodPost,
		Path: "/api/v1/paseo/agents/{agent_id}/open", Summary: "Show an agent in Paseo Desktop on the server's machine",
		Tags: tags, DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *paseoOpenInput) (*noContent, error) {
			r, err := s.paseo.gate()
			if err != nil {
				return nil, err
			}
			// paseo agent open takes the ID as a positional argument, so an ID
			// that looks like a flag must not reach it.
			if strings.HasPrefix(in.AgentID, "-") {
				return nil, huma.Error422UnprocessableEntity("invalid agent id")
			}
			if err := r.Open(ctx, in.AgentID); err != nil {
				return nil, huma.Error502BadGateway(err.Error())
			}
			return &noContent{}, nil
		})
}
