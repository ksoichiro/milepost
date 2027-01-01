package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type runnersOutput struct{ Body []model.Runner }
type runnerOutput struct{ Body *model.Runner }
type runnerEnrollmentOutput struct{ Body *model.RunnerEnrollment }
type runnerJobsOutput struct{ Body []model.RunnerJob }
type runnerJobOutput struct{ Body *model.RunnerJob }
type projectRunnersOutput struct{ Body []model.ProjectRunner }

type addRunnerInput struct{ Body model.CreateRunnerInput }
type runnerNameInput struct {
	Name string `path:"name" doc:"Runner name"`
}
type retryRunnerUpdateInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is asking; an agent actor is refused"`
	Agent string `header:"X-Milepost-Agent" doc:"Set by agent sessions; any value is refused"`
	Name  string `path:"name" doc:"Runner name"`
}
type updateRunnerInput struct {
	Name string `path:"name" doc:"Runner name"`
	Body model.UpdateRunnerInput
}
type runnerProbeInput struct {
	Name string `path:"name" doc:"Runner name"`
	Body model.RunnerProbeInput
}
type listRunnerJobsInput struct {
	State  string `query:"state" doc:"waiting, running, succeeded, failed or canceled"`
	Runner string `query:"runner" doc:"Name of the runner that has the job or is the only one that may run it"`
}
type runnerJobInput struct {
	ID string `path:"id" doc:"Runner job ID"`
}
type projectRunnersInput struct {
	Prefix string `path:"prefix"`
}
type setProjectRunnersInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix"`
	Body   struct {
		Runners []model.ProjectRunnerInput `json:"runners" doc:"In order: the first one that is online is used"`
	}
}
type setDefaultRunnersInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Body  struct {
		Runners []string `json:"runners" doc:"Runner names in order; empty means local"`
	}
}

// registerRunners mounts what the owner uses to manage runners.
func (s *server) registerRunners(api huma.API) {
	tags := []string{"runners"}

	huma.Register(api, huma.Operation{OperationID: "list-runners", Method: http.MethodGet,
		Path: "/api/v1/runners", Summary: "List runners, the server's own machine first", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*runnersOutput, error) {
			out, err := s.st.ListRunners(ctx)
			return &runnersOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "add-runner", Method: http.MethodPost,
		Path: "/api/v1/runners", Summary: "Add a runner and get its one-time code",
		Description: "The code is shown once and is valid for 10 minutes.", Tags: tags, DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *addRunnerInput) (*runnerEnrollmentOutput, error) {
			if !s.hasToken {
				return nil, huma.Error403Forbidden(runnerTokenReason)
			}
			out, err := s.st.AddRunner(ctx, in.Body.Name)
			return &runnerEnrollmentOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "update-runner", Method: http.MethodPatch,
		Path: "/api/v1/runners/{name}", Summary: "Rename, enable, disable or limit a runner", Tags: tags},
		func(ctx context.Context, in *updateRunnerInput) (*runnerOutput, error) {
			out, err := s.st.UpdateRunner(ctx, in.Name, in.Body)
			// A task may have waited for the room a higher limit gives.
			if err == nil && in.Body.MaxSessions != nil && s.autoStart != nil {
				s.autoStart.Wake()
			}
			return &runnerOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "new-runner-code", Method: http.MethodPost,
		Path: "/api/v1/runners/{name}/code", Summary: "Make a new one-time code for a runner",
		Description: "The earlier code stops working.", Tags: tags},
		func(ctx context.Context, in *runnerNameInput) (*runnerEnrollmentOutput, error) {
			if !s.hasToken {
				return nil, huma.Error403Forbidden(runnerTokenReason)
			}
			out, err := s.st.NewRunnerCode(ctx, in.Name)
			return &runnerEnrollmentOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "revoke-runner", Method: http.MethodPost,
		Path: "/api/v1/runners/{name}/revoke", Summary: "End a runner's access",
		Description: "Takes effect on its next request. Its jobs go back to the queue or fail, and its sessions are stopped and cannot be continued. Files on that machine stay.", Tags: tags},
		func(ctx context.Context, in *runnerNameInput) (*runnerOutput, error) {
			out, err := s.st.RevokeRunner(ctx, in.Name)
			if err == nil && s.agent != nil {
				s.agent.NotifyAll()
			}
			return &runnerOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "retry-runner-update", Method: http.MethodPost,
		Path: "/api/v1/runners/{name}/retry-update", Summary: "Let a runner try its failed update again",
		Description: "The runner learns it from its next heartbeat. 409 when its last update did not fail.", Tags: tags},
		func(ctx context.Context, in *retryRunnerUpdateInput) (*runnerOutput, error) {
			// It replaces a program on another machine, so it takes a person, like
			// the update of the server.
			if !isHumanActor(actorFrom(in.Actor), in.Agent) {
				return nil, huma.Error403Forbidden("only a person in the web UI may retry an update")
			}
			out, err := s.st.RetryRunnerUpdate(ctx, in.Name)
			return &runnerOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "probe-runner", Method: http.MethodPost,
		Path: "/api/v1/runners/{name}/probes", Summary: "Ask a runner for its CLI versions, Codex models or usage",
		Description: "Returns the job. Read it again until it has ended to get the result.", Tags: tags, DefaultStatus: http.StatusAccepted},
		func(ctx context.Context, in *runnerProbeInput) (*runnerJobOutput, error) {
			out, err := s.st.StartRunnerProbe(ctx, in.Name, in.Body)
			return &runnerJobOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "list-runner-jobs", Method: http.MethodGet,
		Path: "/api/v1/runner-jobs", Summary: "List runner jobs, newest first", Tags: tags},
		func(ctx context.Context, in *listRunnerJobsInput) (*runnerJobsOutput, error) {
			out, err := s.st.ListRunnerJobs(ctx, in.State, in.Runner)
			return &runnerJobsOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "get-runner-job", Method: http.MethodGet,
		Path: "/api/v1/runner-jobs/{id}", Summary: "Get a runner job with its result", Tags: tags},
		func(ctx context.Context, in *runnerJobInput) (*runnerJobOutput, error) {
			out, err := s.st.GetRunnerJob(ctx, in.ID)
			return &runnerJobOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "cancel-runner-job", Method: http.MethodPost,
		Path: "/api/v1/runner-jobs/{id}/cancel", Summary: "Cancel a runner job",
		Description: "A waiting job is canceled at once and a running one when its runner has stopped it. 409 for a job that has ended, or one that has begun and changes something.", Tags: tags},
		func(ctx context.Context, in *runnerJobInput) (*runnerJobOutput, error) {
			out, err := s.st.CancelRunnerJob(ctx, in.ID)
			return &runnerJobOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "get-project-runners", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/runners", Summary: "List the runners of a project in order",
		Description: "Empty means that the project runs on the server's own machine.", Tags: tags},
		func(ctx context.Context, in *projectRunnersInput) (*projectRunnersOutput, error) {
			out, err := s.st.ProjectRunners(ctx, upper(in.Prefix))
			return &projectRunnersOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "set-project-runners", Method: http.MethodPut,
		Path: "/api/v1/projects/{prefix}/runners", Summary: "Replace the runners of a project",
		Description: "Each runner checks its path when it is online. A project that merges locally can list only one runner.", Tags: tags},
		func(ctx context.Context, in *setProjectRunnersInput) (*projectRunnersOutput, error) {
			out, err := s.st.SetProjectRunners(ctx, actorFrom(in.Actor), upper(in.Prefix), in.Body.Runners)
			return &projectRunnersOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "get-default-runners", Method: http.MethodGet,
		Path: "/api/v1/runner-defaults", Summary: "List the runners for work that belongs to no project", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*projectRunnersOutput, error) {
			out, err := s.st.DefaultRunners(ctx)
			return &projectRunnersOutput{Body: out}, mapErr(err)
		})

	huma.Register(api, huma.Operation{OperationID: "set-default-runners", Method: http.MethodPut,
		Path: "/api/v1/runner-defaults", Summary: "Replace the runners for work that belongs to no project", Tags: tags},
		func(ctx context.Context, in *setDefaultRunnersInput) (*projectRunnersOutput, error) {
			out, err := s.st.SetDefaultRunners(ctx, actorFrom(in.Actor), in.Body.Runners)
			return &projectRunnersOutput{Body: out}, mapErr(err)
		})
}
