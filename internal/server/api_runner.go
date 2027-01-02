package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/store"
)

const (
	// runnerPrefix holds the endpoints a runner token opens. The trailing slash
	// keeps the owner's /api/v1/runners and /api/v1/runner-jobs out of it.
	runnerPrefix       = "/api/v1/runner/"
	runnerRegisterPath = runnerPrefix + "register"

	runnerTokenReason     = "Runners require a server token"
	runnerUnauthorized    = "missing or invalid runner token"
	runnerResultBodyLimit = 8 << 20
	runnerLogBodyLimit    = 2 << 20
	// runnerBodyTimeout leaves time for a large result over a slow link.
	runnerBodyTimeout = time.Minute
	// maxRunnerLogSize bounds the log of one claim, like a runaway tool's output.
	maxRunnerLogSize = 64 << 20
)

type runnerIDKey struct{}

// runnerAuth is the authentication of the runner endpoints. It is separate from
// tokenAuth, so the server token does not open them and a runner token opens
// nothing else. Registration is left open here: its one-time code is the
// credential.
func runnerAuth(st *store.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == runnerRegisterPath {
				next.ServeHTTP(w, r)
				return
			}
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || token == "" {
				writeProblem(w, http.StatusUnauthorized, "Unauthorized", runnerUnauthorized)
				return
			}
			id, err := st.RunnerIDByToken(r.Context(), token)
			switch {
			case errors.Is(err, store.ErrRunnerRevoked):
				writeProblem(w, http.StatusUnauthorized, "Unauthorized", err.Error())
				return
			case err != nil:
				slog.Error("check runner token", "err", err)
				writeProblem(w, http.StatusInternalServerError, "Internal Server Error", "internal server error")
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), runnerIDKey{}, id)))
		})
	}
}

// apiAuth sends each request through the authentication of its path.
func apiAuth(st *store.Store, token string, next http.Handler) http.Handler {
	runner, owner, session, term := runnerAuth(st)(next), tokenAuth(token)(next), sessionAuth(st, next), terminalAuth(st)(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, runnerPrefix) {
			runner.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, terminalHostPrefix) {
			term.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, apiPrefix) && r.URL.Path != healthPath && model.IsSessionToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			session.ServeHTTP(w, r)
			return
		}
		owner.ServeHTTP(w, r)
	})
}

// runnerFrom returns the runner the request was authenticated as. The MCP tools
// call the API behind the authentication, so its absence is checked here again.
func runnerFrom(ctx context.Context) (string, error) {
	id, _ := ctx.Value(runnerIDKey{}).(string)
	if id == "" {
		return "", huma.Error401Unauthorized(runnerUnauthorized)
	}
	return id, nil
}

// runnerErr maps the error of a runner endpoint. 401 tells the runner to stop,
// also when it was revoked between the authentication and the call.
func runnerErr(err error) error {
	if errors.Is(err, store.ErrRunnerRevoked) {
		return huma.Error401Unauthorized(err.Error())
	}
	return mapErr(err)
}

// runnerLogs appends to the run logs of runner jobs.
type runnerLogs struct {
	dir string
	// mu keeps the size check and the write of an append together.
	mu sync.Mutex
}

// RunnerLogAppender returns the function that appends to the run logs in dir,
// for the server's own worker, which reports without HTTP. A claim belongs to
// one runner, so this and the endpoint never write the same file.
func RunnerLogAppender(dir string) func(name string, offset int64, data []byte) (int64, error) {
	return (&runnerLogs{dir: dir}).append
}

var errLogGap = errors.New("the log is shorter than the offset")

// append writes data at offset and returns the size of the log. Data that
// overlaps what is there is written again, so a repeated request is harmless.
func (l *runnerLogs) append(name string, offset int64, data []byte) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(refine.RunLogPath(l.dir, name), os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // the name is built from the job's ID in the database
	if err != nil {
		return 0, err
	}
	size, err := f.Seek(0, io.SeekEnd)
	if err == nil && offset > size {
		err = errLogGap
	}
	if err == nil {
		if room := maxRunnerLogSize - offset; int64(len(data)) > room {
			data = data[:max(room, 0)]
		}
		_, err = f.WriteAt(data, offset)
		size = max(size, offset+int64(len(data)))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return size, err
}

type runnerRegisterInput struct{ Body model.RunnerRegisterInput }
type runnerRegisterOutput struct{ Body *model.RunnerRegistration }
type runnerHeartbeatInput struct{ Body model.RunnerHeartbeat }
type runnerHeartbeatOutput struct{ Body *model.RunnerHeartbeatReply }

type runnerClaimInput struct {
	Wait string `query:"wait" doc:"How long to wait for a job, as a duration; 25s when empty, 60s at most"`
	Body model.RunnerClaimRequest
}
type runnerClaimOutput struct{ Body *model.RunnerClaimReply }

type runnerLogInput struct {
	ID   string `path:"id" doc:"Runner job ID"`
	Body model.RunnerJobLog
}
type runnerLogOutput struct{ Body model.RunnerJobLogSize }

type runnerResultInput struct {
	ID   string `path:"id" doc:"Runner job ID"`
	Body model.RunnerJobReport
}

// runnerImageInput has the claim token in a header, which logs of the request
// path do not show.
type runnerImageInput struct {
	ID         string `path:"id"`
	Image      string `path:"image"`
	ClaimToken string `header:"X-Milepost-Claim-Token" required:"true" doc:"The claim_token of the job"`
}

// registerRunner mounts what a runner process calls. Every operation here needs
// the runner token, except the registration that hands it out.
func (s *server) registerRunner(api huma.API, logDir string, sessionFiles time.Duration, commit string) {
	tags := []string{"runner"}
	logs := &runnerLogs{dir: logDir}

	huma.Register(api, huma.Operation{OperationID: "register-runner", Method: http.MethodPost,
		Path: runnerRegisterPath, Summary: "Exchange a one-time code for a runner token",
		Description: "Needs no other authentication. The token is shown once.", Tags: tags},
		func(ctx context.Context, in *runnerRegisterInput) (*runnerRegisterOutput, error) {
			if !s.hasToken {
				return nil, huma.Error403Forbidden(runnerTokenReason)
			}
			out, err := s.st.RegisterRunner(ctx, in.Body.Code)
			return &runnerRegisterOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "runner-heartbeat", Method: http.MethodPost,
		Path: runnerPrefix + "heartbeat", Summary: "Report that a runner is alive and extend its jobs",
		Description: "409 means that another process of the runner has taken over.", Tags: tags},
		func(ctx context.Context, in *runnerHeartbeatInput) (*runnerHeartbeatOutput, error) {
			id, err := runnerFrom(ctx)
			if err != nil {
				return nil, err
			}
			out, err := s.st.HeartbeatRunner(ctx, id, in.Body)
			if out != nil {
				out.SessionFilesMS = sessionFiles.Milliseconds()
				out.ServerCommit = commit
			}
			return &runnerHeartbeatOutput{Body: out}, runnerErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "claim-runner-jobs", Method: http.MethodPost,
		Path: runnerPrefix + "claim", Summary: "Wait for jobs and cancellations", Tags: tags},
		func(ctx context.Context, in *runnerClaimInput) (*runnerClaimOutput, error) {
			id, err := runnerFrom(ctx)
			if err != nil {
				return nil, err
			}
			wait := defaultPollWait
			if in.Wait != "" {
				if wait, err = time.ParseDuration(in.Wait); err != nil || wait < 0 {
					return nil, huma.Error422UnprocessableEntity("wait must be a duration such as 25s")
				}
			}
			out, err := s.st.WaitRunnerJobs(ctx, id, in.Body, min(wait, maxPollWait))
			if err != nil && ctx.Err() != nil {
				// The runner left or the server is stopping. Nothing was claimed.
				return &runnerClaimOutput{Body: &model.RunnerClaimReply{Jobs: []model.RunnerClaimedJob{}, Canceled: []string{}}}, nil
			}
			return &runnerClaimOutput{Body: out}, runnerErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "append-runner-job-log", Method: http.MethodPost,
		Path: runnerPrefix + "jobs/{id}/log", Summary: "Append to the run log of a job at an offset",
		Description: "409 means that the claim is no longer current, or that the offset is past the end of the log.",
		Tags:        tags, MaxBodyBytes: runnerLogBodyLimit, BodyReadTimeout: runnerBodyTimeout},
		func(ctx context.Context, in *runnerLogInput) (*runnerLogOutput, error) {
			id, err := runnerFrom(ctx)
			if err != nil {
				return nil, err
			}
			if logs.dir == "" {
				return nil, huma.Error503ServiceUnavailable("Run logs are not configured")
			}
			name, err := s.st.RunnerJobLogName(ctx, id, in.ID, in.Body.ClaimToken)
			if err != nil {
				return nil, runnerErr(err)
			}
			size, err := logs.append(name, in.Body.Offset, in.Body.Data)
			if errors.Is(err, errLogGap) {
				return nil, huma.Error409Conflict(fmt.Sprintf("%s: it has %d bytes", err, size))
			}
			if err != nil {
				return nil, mapErr(fmt.Errorf("write run log in %s: %w", filepath.Base(logs.dir), err))
			}
			return &runnerLogOutput{Body: model.RunnerJobLogSize{Size: size}}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "get-runner-job-image", Method: http.MethodGet,
		Path: runnerPrefix + "jobs/{id}/images/{image}", Summary: "An image that a claimed job shows",
		Description: "Only images the job names can be read, and only under its current claim. 409 means that the claim is no longer current.",
		Tags:        tags,
		Responses: map[string]*huma.Response{"200": {Description: "The image", Content: map[string]*huma.MediaType{
			"image/*": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}}},
		func(ctx context.Context, in *runnerImageInput) (*agentImageOutput, error) {
			id, err := runnerFrom(ctx)
			if err != nil {
				return nil, err
			}
			imgs, err := s.taskImageGate()
			if err != nil {
				return nil, err
			}
			taskID, err := s.st.RunnerJobImageTask(ctx, id, in.ID, in.ClaimToken, in.Image)
			if err != nil {
				return nil, runnerErr(err)
			}
			data, mediaType, err := imgs.Open(taskID, in.Image)
			if err != nil {
				return nil, mapTaskImageErr(err)
			}
			return &agentImageOutput{ContentType: mediaType, CacheControl: "no-store", NoSniff: "nosniff", Body: data}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "report-runner-job", Method: http.MethodPost,
		Path: runnerPrefix + "jobs/{id}/result", Summary: "Report how a job ended",
		Description: "At most one report of a job is accepted. 409 means that the claim is no longer current.",
		Tags:        tags, DefaultStatus: http.StatusNoContent, MaxBodyBytes: runnerResultBodyLimit, BodyReadTimeout: runnerBodyTimeout},
		func(ctx context.Context, in *runnerResultInput) (*noContent, error) {
			id, err := runnerFrom(ctx)
			if err != nil {
				return nil, err
			}
			if err := s.st.ReportRunnerJob(ctx, id, in.ID, in.Body); err != nil {
				return nil, runnerErr(err)
			}
			return &noContent{}, nil
		})
}
