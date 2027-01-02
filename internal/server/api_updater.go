package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/updater"
	"github.com/ksoichiro/milepost/internal/updater/release"
)

// UpdaterBuild is the newest published build of main.
type UpdaterBuild struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
	Version string `json:"version"`
	// Available is the server's answer to "may this build be installed".
	Available bool `json:"available" doc:"Whether an update to it is possible: false for the running build and for an older one"`
	Newer     int  `json:"newer" doc:"How many commits of main it is ahead of the running build; negative when that one is newer, and 0 also when the running build does not know its place"`
	// CompareURL is empty when the running commit is not known or is this one.
	CompareURL string `json:"compare_url" doc:"Page with the commits in between, empty when there is none"`
}

// UpdaterSession is a live session whose host would be too old after the update.
type UpdaterSession struct {
	SessionID string `json:"session_id"`
	DisplayID string `json:"display_id" doc:"Empty for a chat about no task"`
	Title     string `json:"title"`
	Runner    string `json:"runner"`
}

// UpdaterStatus mirrors updater.Status under its own schema name, because
// the generated OpenAPI already has a Status schema (a task status).
type UpdaterStatus struct {
	State       string     `json:"state" enum:"idle,downloading,checking,backing_up,swapping,verifying,rolling_back,succeeded,failed,rolled_back"`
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
// the updater. Until then the status still says idle.
type UpdaterRequested struct {
	SHA         string    `json:"sha"`
	RequestedBy string    `json:"requested_by"`
	RequestedAt time.Time `json:"requested_at"`
}

// UpdaterInfo is the body of GET /api/v1/updater.
type UpdaterInfo struct {
	Configured     bool          `json:"configured" doc:"false when the server has no [updater] enabled = true, and nothing else is filled"`
	ServiceManager string        `json:"service_manager" enum:"launchd,systemd," doc:"What starts the server and the updater"`
	Status         UpdaterStatus `json:"status"`
	Version        string        `json:"version" doc:"The version this server is running"`
	SHA            string        `json:"sha" doc:"The commit it was built from, empty when not known"`
	Subject        string        `json:"subject" doc:"Title of that commit, empty when it has no published build"`
	// Latest stays the last one that was read when a later look fails.
	Latest              *UpdaterBuild       `json:"latest,omitempty" doc:"Absent when the published builds cannot be read"`
	LatestError         string              `json:"latest_error" doc:"Why the last look at the published builds failed"`
	Requested           *UpdaterRequested   `json:"requested,omitempty" doc:"Present while a request waits for the updater"`
	RunningWork         []model.RunningWork `json:"running_work" doc:"What a restart would interrupt"`
	WaitingRunners      []string            `json:"waiting_runners" doc:"Runners that get no jobs after an update to the latest build until they are updated too"`
	RestartSessions     []UpdaterSession    `json:"restart_sessions" doc:"Live sessions to restart after an update to the latest build"`
	ServiceFilesCommand string              `json:"service_files_command" doc:"Command that installs the service files of this build, empty when they are installed"`
	Logs                []string            `json:"logs" doc:"Log names, newest first"`
}

type updaterInfoOutput struct{ Body UpdaterInfo }

type updaterRequestInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is asking; an agent actor is refused"`
	Agent string `header:"X-Milepost-Agent" doc:"Set by agent sessions; any value is refused"`
	Body  struct {
		SHA string `json:"sha" minLength:"40" maxLength:"40" pattern:"^[0-9a-f]+$" doc:"A commit of main with a published build, as shown by GET /api/v1/updater"`
	}
}

// UpdaterCheck is the body of POST /api/v1/updater/check.
type UpdaterCheck struct {
	SHA     string `json:"sha" doc:"Commit of the newest published build"`
	Subject string `json:"subject"`
	Changed bool   `json:"changed" doc:"True when it is another one than before the check"`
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
// A session on a runner has a token that does not open these routes at all.
var agentActors = map[string]bool{unknownActor: true, "agent": true, "claude-code": true, "codex": true}

func isHumanActor(actor, agentHeader string) bool {
	return actor != "" && !agentActors[actor] && agentHeader == ""
}

func errUpdaterNotConfigured() error {
	return huma.NewError(http.StatusServiceUnavailable, "the remote update is not set up: set enabled = true under [updater] in config.toml")
}

// unmarkedHostProtocol is the protocol of a session's host that does not say
// which one it speaks.
const unmarkedHostProtocol = 4

// hostProtocol returns the protocol the host of a session speaks.
func (s *server) hostProtocol(sessionID string) int {
	if p, ok := s.hostProtocols.Load(sessionID); ok && p.(int) > 0 {
		return p.(int)
	}
	return unmarkedHostProtocol
}

// leftBehind reports whether a server that speaks protocol next no longer
// serves a client that speaks old.
func leftBehind(old, next int) bool { return old < next-1 }

func (u *updates) build(m *release.Manifest) *UpdaterBuild {
	b := &UpdaterBuild{SHA: m.Commit, Subject: m.Subject, Version: m.Version,
		Available: updater.Allowed(*m, u.Commit, u.Clean, u.Sequence) == nil}
	if u.Sequence > 0 {
		b.Newer = m.Sequence - u.Sequence
	}
	if u.Commit != "" && u.Commit != m.Commit {
		b.CompareURL = updater.Repository + "/compare/" + u.Commit + "..." + m.Commit
	}
	return b
}

// fillLeftBehind names the runners and sessions that protocol next would no
// longer serve.
func (s *server) fillLeftBehind(ctx context.Context, info *UpdaterInfo, next int) error {
	runners, err := s.st.ListRunners(ctx)
	if err != nil {
		return err
	}
	for _, r := range runners {
		// A runner that never connected has no protocol. The server's own machine
		// gets the new binary with the update.
		if r.ID != model.LocalRunnerID && r.Enabled && r.RevokedAt == nil && r.Protocol > 0 && leftBehind(r.Protocol, next) {
			info.WaitingRunners = append(info.WaitingRunners, r.Name)
		}
		for _, a := range r.Sessions {
			if !leftBehind(s.hostProtocol(a.SessionID), next) {
				continue
			}
			info.RestartSessions = append(info.RestartSessions, UpdaterSession{
				SessionID: a.SessionID, DisplayID: a.DisplayID, Title: a.Title, Runner: r.Name})
		}
	}
	return nil
}

func (s *server) registerUpdater(api huma.API) {
	tags := []string{"updater"}
	u := s.updates
	huma.Register(api, huma.Operation{OperationID: "get-updater", Method: http.MethodGet,
		Path: "/api/v1/updater", Summary: "Read the state of the remote update", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*updaterInfoOutput, error) {
			info := UpdaterInfo{RunningWork: []model.RunningWork{}, WaitingRunners: []string{}, RestartSessions: []UpdaterSession{},
				Logs: []string{}, Status: UpdaterStatus{State: string(updater.StateIdle)}}
			if u == nil {
				return &updaterInfoOutput{Body: info}, nil
			}
			info.Configured = true
			info.ServiceManager = u.ServiceManager
			info.Version, info.SHA = s.version, u.Commit
			latest, err := u.published()
			if err != nil {
				info.LatestError = err.Error()
			}
			if latest != nil {
				info.Latest = u.build(latest)
				if err := s.fillLeftBehind(ctx, &info, latest.Protocol); err != nil {
					return nil, mapErr(err)
				}
			}
			info.Subject = u.runningSubject()
			info.ServiceFilesCommand = u.serviceFilesCommand()
			// After the look at the builds, which can take seconds.
			info.Status = toUpdaterStatus(updater.ReadStatus(u.Dir))
			info.Logs = append(info.Logs, updater.ListLogs(u.Dir)...)
			if req, ok := updater.ReadRequest(u.Dir); ok {
				info.Requested = &UpdaterRequested{SHA: req.SHA, RequestedBy: req.RequestedBy, RequestedAt: req.RequestedAt}
			}
			if info.RunningWork, err = s.st.RunningWork(ctx); err != nil {
				return nil, mapErr(err)
			}
			return &updaterInfoOutput{Body: info}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "request-update", Method: http.MethodPost,
		Path: "/api/v1/updater/requests", Summary: "Ask the updater to update the server to a published build of main", Tags: tags,
		DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *updaterRequestInput) (*noContent, error) {
			if u == nil {
				return nil, errUpdaterNotConfigured()
			}
			actor := actorFrom(in.Actor)
			if !isHumanActor(actor, in.Agent) {
				return nil, huma.Error403Forbidden("only a person in the web UI may start an update")
			}
			if u.busy() {
				return nil, huma.Error409Conflict(updater.ErrBusy.Error())
			}
			// The updater checks all of this again. Here it is for an answer that
			// the dialog can show.
			m, err := u.Source.Manifest(ctx, in.Body.SHA)
			if errors.Is(err, updater.ErrNoBuild) {
				return nil, huma.Error422UnprocessableEntity("there is no published build of " + in.Body.SHA)
			}
			if err != nil {
				return nil, huma.NewError(http.StatusBadGateway, err.Error())
			}
			if err := updater.Allowed(m, u.Commit, u.Clean, u.Sequence); err != nil {
				return nil, huma.Error422UnprocessableEntity(err.Error())
			}
			err = updater.WriteRequest(u.Dir, updater.Request{SHA: in.Body.SHA, RequestedBy: actor, RequestedAt: time.Now().UTC()})
			if errors.Is(err, updater.ErrBusy) {
				return nil, huma.Error409Conflict(err.Error())
			}
			if err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "check-updates", Method: http.MethodPost,
		Path: "/api/v1/updater/check", Summary: "Look for a newer published build now", Tags: tags},
		func(ctx context.Context, in *updaterCheckInput) (*updaterCheckOutput, error) {
			if u == nil {
				return nil, errUpdaterNotConfigured()
			}
			// It makes the server call GitHub, so it takes the same human actor as
			// an update.
			if !isHumanActor(actorFrom(in.Actor), in.Agent) {
				return nil, huma.Error403Forbidden("only a person in the web UI may check for updates")
			}
			before, _ := u.published()
			m, err := u.refresh(ctx)
			if err != nil {
				return nil, huma.NewError(http.StatusBadGateway, err.Error())
			}
			return &updaterCheckOutput{Body: UpdaterCheck{SHA: m.Commit, Subject: m.Subject,
				Changed: before == nil || before.Commit != m.Commit}}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-updater-log", Method: http.MethodGet,
		Path: "/api/v1/updater/logs/{name}", Summary: "Read the log of one update", Tags: tags},
		func(_ context.Context, in *updaterLogInput) (*updaterLogOutput, error) {
			if u == nil {
				return nil, errUpdaterNotConfigured()
			}
			text, err := updater.ReadLog(u.Dir, in.Name)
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
