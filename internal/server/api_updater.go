package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/updater"
)

// UpdaterMain is the commit of main an update would build.
type UpdaterMain struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

// UpdaterStatus mirrors updater.Status under its own schema name, because
// the generated OpenAPI already has a Status schema (a task status).
type UpdaterStatus struct {
	State       string     `json:"state" enum:"idle,testing,building,backing_up,swapping,verifying,rolling_back,succeeded,failed,rolled_back"`
	SHA         string     `json:"sha,omitempty"`
	FromVersion string     `json:"from_version,omitempty"`
	ToVersion   string     `json:"to_version,omitempty"`
	Message     string     `json:"message,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

func toUpdaterStatus(st updater.Status) UpdaterStatus {
	return UpdaterStatus{State: string(st.State), SHA: st.SHA, FromVersion: st.FromVersion, ToVersion: st.ToVersion,
		Message: st.Message, StartedAt: st.StartedAt, FinishedAt: st.FinishedAt}
}

// UpdaterRequested is an update that was asked for and not yet picked up by
// the updater agent. Until then the status still says idle.
type UpdaterRequested struct {
	SHA         string    `json:"sha"`
	RequestedBy string    `json:"requested_by"`
	RequestedAt time.Time `json:"requested_at"`
}

// UpdaterInfo is the body of GET /api/v1/updater.
type UpdaterInfo struct {
	Configured  bool                `json:"configured" doc:"false when the server has no [updater] repo_path, and nothing else is filled"`
	Status      UpdaterStatus       `json:"status"`
	Version     string              `json:"version" doc:"The version this server is running"`
	Requested   *UpdaterRequested   `json:"requested,omitempty" doc:"Present while a request waits for the updater agent"`
	Main        *UpdaterMain        `json:"main,omitempty" doc:"Absent when main cannot be resolved in the repository"`
	RunningWork []model.RunningWork `json:"running_work" doc:"What a restart would interrupt"`
	Logs        []string            `json:"logs" doc:"Log names, newest first"`
}

type updaterInfoOutput struct{ Body UpdaterInfo }

type updaterRequestInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is asking; an agent actor is refused"`
	Agent string `header:"X-Milepost-Agent" doc:"Set by agent sessions; any value is refused"`
	Body  struct {
		SHA string `json:"sha" minLength:"7" maxLength:"64" pattern:"^[0-9a-f]+$" doc:"A commit on main, as shown by GET /api/v1/updater"`
	}
}

// UpdaterCheck is the body of POST /api/v1/updater/check.
type UpdaterCheck struct {
	SHA      string `json:"sha" doc:"Local main after the check"`
	Subject  string `json:"subject"`
	Advanced bool   `json:"advanced" doc:"True when local main moved to origin/main"`
	Message  string `json:"message" doc:"Why main did not move, or that it is current; empty when it moved"`
}

type updaterCheckInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is asking; an agent actor is refused"`
	Agent string `header:"X-Milepost-Agent" doc:"Set by agent sessions; any value is refused"`
}

type updaterCheckOutput struct{ Body UpdaterCheck }

type updaterLogInput struct {
	Name string `path:"name"`
}

type updaterLogOutput struct {
	Body struct {
		Name string `json:"name"`
		Text string `json:"text"`
	}
}

// agentActors are the actor names agents send by default. The header is
// client-controlled, so this keeps out accidents and the agents' usual path
// (MCP and CLI), not a determined local process. An agent session also marks
// its requests with X-Milepost-Agent, which is refused whatever the actor says.
var agentActors = map[string]bool{unknownActor: true, "agent": true, "claude-code": true, "codex": true}

func isHumanActor(actor, agentHeader string) bool {
	return actor != "" && !agentActors[actor] && agentHeader == ""
}

func errUpdaterNotConfigured() error {
	return huma.NewError(http.StatusServiceUnavailable, "the remote update is not set up: set [updater] repo_path in config.toml")
}

func (s *server) registerUpdater(api huma.API) {
	tags := []string{"updater"}
	huma.Register(api, huma.Operation{OperationID: "get-updater", Method: http.MethodGet,
		Path: "/api/v1/updater", Summary: "Read the state of the remote update", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*updaterInfoOutput, error) {
			info := UpdaterInfo{RunningWork: []model.RunningWork{}, Logs: []string{}, Status: UpdaterStatus{State: string(updater.StateIdle)}}
			if s.updaterRepo == "" {
				return &updaterInfoOutput{Body: info}, nil
			}
			info.Configured = true
			info.Version = s.version
			info.Status = toUpdaterStatus(updater.ReadStatus(s.updaterDir))
			info.Logs = append(info.Logs, updater.ListLogs(s.updaterDir)...)
			if req, ok := updater.ReadRequest(s.updaterDir); ok {
				info.Requested = &UpdaterRequested{SHA: req.SHA, RequestedBy: req.RequestedBy, RequestedAt: req.RequestedAt}
			}
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if sha, subject, err := updater.MainSHA(cctx, s.updaterRepo); err != nil {
				slog.Warn("resolve main for the update", "err", err)
			} else {
				info.Main = &UpdaterMain{SHA: sha, Subject: subject}
			}
			work, err := s.st.RunningWork(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			info.RunningWork = work
			return &updaterInfoOutput{Body: info}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "request-update", Method: http.MethodPost,
		Path: "/api/v1/updater/requests", Summary: "Ask the updater to update the server to a commit of main", Tags: tags,
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *updaterRequestInput) (*noContent, error) {
			if s.updaterRepo == "" {
				return nil, errUpdaterNotConfigured()
			}
			actor := actorFrom(in.Actor)
			if !isHumanActor(actor, in.Agent) {
				return nil, huma.Error403Forbidden("only a person in the web UI may start an update")
			}
			on, err := updater.OnMain(ctx, s.updaterRepo, in.Body.SHA)
			if err != nil {
				return nil, mapErr(err)
			}
			if !on {
				return nil, huma.Error422UnprocessableEntity(in.Body.SHA + " is not a commit on main")
			}
			err = updater.WriteRequest(s.updaterDir, updater.Request{SHA: in.Body.SHA, RequestedBy: actor, RequestedAt: time.Now().UTC()})
			if errors.Is(err, updater.ErrBusy) {
				return nil, huma.Error409Conflict(err.Error())
			}
			if err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "check-updates", Method: http.MethodPost,
		Path: "/api/v1/updater/check", Summary: "Fetch origin and bring the local main branch up to origin/main", Tags: tags},
		func(ctx context.Context, in *updaterCheckInput) (*updaterCheckOutput, error) {
			if s.updaterRepo == "" {
				return nil, errUpdaterNotConfigured()
			}
			// It moves the owner's main checkout, so it takes the same human
			// actor as an update.
			if !isHumanActor(actorFrom(in.Actor), in.Agent) {
				return nil, huma.Error403Forbidden("only a person in the web UI may check for updates")
			}
			cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			defer cancel()
			res, err := updater.Check(cctx, s.updaterRepo)
			if err != nil {
				slog.Warn("check for updates", "err", err)
				return nil, huma.NewError(http.StatusBadGateway, err.Error())
			}
			return &updaterCheckOutput{Body: UpdaterCheck{SHA: res.SHA, Subject: res.Subject, Advanced: res.Advanced, Message: res.Message}}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-updater-log", Method: http.MethodGet,
		Path: "/api/v1/updater/logs/{name}", Summary: "Read the log of one update", Tags: tags},
		func(_ context.Context, in *updaterLogInput) (*updaterLogOutput, error) {
			if s.updaterRepo == "" {
				return nil, errUpdaterNotConfigured()
			}
			text, err := updater.ReadLog(s.updaterDir, in.Name)
			if errors.Is(err, updater.ErrNotFound) {
				return nil, huma.Error404NotFound("no such log")
			}
			if err != nil {
				return nil, mapErr(err)
			}
			out := &updaterLogOutput{}
			out.Body.Name, out.Body.Text = in.Name, text
			return out, nil
		})
}
