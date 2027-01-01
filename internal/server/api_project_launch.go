package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type launchProjectInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Body  model.LaunchProjectInput
}

type launchProjectOutput struct{ Body *model.ProjectLaunch }

func (s *server) registerProjectLaunch(api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "launch-project", Method: http.MethodPost,
		Path: "/api/v1/project-launches", Summary: "Create a project with a new local repository and its auto starts on",
		Description: "Creates the project, makes its repository as create-project-repository does without a URL, and turns on refine_auto_start and agent_auto_start. " +
			"An Ask chat on a runner may call it, and gets the repository on that runner. " +
			"The project is kept when a later step fails: incomplete names the step and the reason. " +
			"With repo_creation in the project the repository is not there yet, and the auto starts are off.",
		Tags: []string{"projects"}, DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *launchProjectInput) (*launchProjectOutput, error) {
			out, err := s.launchProject(ctx, actorFrom(in.Actor), in.Body)
			if err != nil {
				return nil, err
			}
			return &launchProjectOutput{Body: out}, nil
		})
}

// launchProject returns an error only when there is no project. What fails
// after that is part of the answer, so that the caller learns of the project.
func (s *server) launchProject(ctx context.Context, actor string, in model.LaunchProjectInput) (*model.ProjectLaunch, error) {
	p, err := s.st.CreateProject(ctx, actor, model.CreateProjectInput{
		Prefix: in.Prefix, Name: in.Name, Description: in.Description, RefineLanguage: &in.RefineLanguage,
	})
	if err != nil {
		return nil, mapErr(err)
	}
	incomplete := func(step string, err error) (*model.ProjectLaunch, error) {
		_, reason := problemOf(err)
		return &model.ProjectLaunch{Project: p, Incomplete: &model.LaunchIncomplete{Step: step, Reason: reason}}, nil
	}
	made, err := s.createRepository(ctx, actor, p.Prefix, "")
	if err != nil {
		return incomplete(model.LaunchStepRepository, err)
	}
	p = made
	if p.RepoCreation != nil {
		return &model.ProjectLaunch{Project: p}, nil
	}
	on := true
	started, err := s.st.UpdateProject(ctx, actor, p.Prefix, model.UpdateProjectInput{RefineAutoStart: &on, AgentAutoStart: &on})
	if err != nil {
		return incomplete(model.LaunchStepAutoStart, mapErr(err))
	}
	started.RunnerPaths = made.RunnerPaths
	return &model.ProjectLaunch{Project: started}, nil
}
