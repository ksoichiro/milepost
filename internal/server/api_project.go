package server

import (
	"cmp"
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

// Write inputs declare the actor header so it shows up in OpenAPI. The
// fields are spelled out per struct rather than embedded.
type prefixInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
}

type listProjectsInput struct {
	IncludeArchived bool `query:"include_archived"`
}

type createProjectInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Body  model.CreateProjectInput
}

type updateProjectInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.UpdateProjectInput
}

type createRepositoryInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.CreateRepositoryInput
}

type createTypeInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.CreateTypeInput
}

type updateTypeInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.UpdateTypeInput
}

type createStatusInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.CreateStatusInput
}

type updateStatusInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.UpdateStatusInput
}

type moveStatusInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.MoveInput
}

type moveTypeInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.MoveInput
}

type deleteInput struct {
	Actor       string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID          string `path:"id"`
	ReplaceWith string `query:"replace_with" doc:"ID of the row to move tasks to"`
}

type movedOutInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Days   int    `query:"days" minimum:"1" maximum:"30" default:"7" doc:"How many days back to list"`
}

type movedOutOutput struct{ Body []model.MovedOutTask }

type projectOutput struct{ Body *model.Project }
type projectsOutput struct{ Body []model.ProjectSummary }
type typeOutput struct{ Body *model.TaskType }
type typesOutput struct{ Body []model.TaskType }
type statusOutput struct{ Body *model.Status }
type statusesOutput struct{ Body []model.Status }
type noContent struct{}

func upper(prefix string) string { return strings.ToUpper(prefix) }

// replacePtr maps the optional replace_with query value to the store argument.
func replacePtr(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func (s *server) registerProjects(api huma.API) {
	tags := []string{"projects"}
	huma.Register(api, huma.Operation{OperationID: "list-projects", Method: http.MethodGet,
		Path: "/api/v1/projects", Summary: "List projects", Tags: tags},
		func(ctx context.Context, in *listProjectsInput) (*projectsOutput, error) {
			ps, err := s.st.ListProjectSummaries(ctx, in.IncludeArchived)
			if err != nil {
				return nil, mapErr(err)
			}
			if ps == nil {
				ps = []model.ProjectSummary{}
			}
			for i := range ps {
				if ps[i].RepoPath != nil {
					ps[i].RepoURL = s.repoReader.OriginURL(ctx, *ps[i].RepoPath)
				}
			}
			paths, err := s.st.RunnerPaths(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			for i := range ps {
				ps[i].RunnerPaths = paths[ps[i].Prefix].Paths()
				// The server has no checkout to ask, but the check of a runner's
				// path has read it.
				for _, p := range paths[ps[i].Prefix] {
					ps[i].RepoURL = cmp.Or(ps[i].RepoURL, p.OriginURL)
				}
				useRunnerPath(ctx, &ps[i].Project, paths)
			}
			return &projectsOutput{Body: ps}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-project", Method: http.MethodPost,
		Path: "/api/v1/projects", Summary: "Create a project", Tags: tags, DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createProjectInput) (*projectOutput, error) {
			p, err := s.st.CreateProject(ctx, actorFrom(in.Actor), in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &projectOutput{Body: p}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-project", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}", Summary: "Get a project", Tags: tags},
		func(ctx context.Context, in *prefixInput) (*projectOutput, error) {
			p, err := s.st.GetProject(ctx, upper(in.Prefix))
			if err != nil {
				return nil, mapErr(err)
			}
			paths, err := s.st.RunnerPaths(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			useRunnerPath(ctx, p, paths)
			return &projectOutput{Body: p}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-project", Method: http.MethodPatch,
		Path: "/api/v1/projects/{prefix}", Summary: "Update a project", Tags: tags},
		func(ctx context.Context, in *updateProjectInput) (*projectOutput, error) {
			p, err := s.st.UpdateProject(ctx, actorFrom(in.Actor), upper(in.Prefix), in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &projectOutput{Body: p}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-project-repository", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/repository", Summary: "Create or clone the project's repository",
		Description: "Runs git init (no url) or git clone under the server's repos directory and sets repo_path. " +
			"Refused when the project already has a repo_path (409) or the directory exists (422).",
		Tags: tags},
		func(ctx context.Context, in *createRepositoryInput) (*projectOutput, error) {
			if s.repos == nil {
				return nil, huma.Error503ServiceUnavailable("repository creation is not configured on this server")
			}
			p, err := s.repos.Create(ctx, s.st, actorFrom(in.Actor), upper(in.Prefix), strings.TrimSpace(in.Body.URL))
			if err != nil {
				return nil, mapErr(err)
			}
			return &projectOutput{Body: p}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "list-moved-out-tasks", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/moved-out", Summary: "List tasks recently moved out of a project",
		Description: "Tasks moved to another project in the last days and not moved back, newest first, " +
			"with the ID they had here. The inbox shows them as Sorted recently.",
		Tags: tags},
		func(ctx context.Context, in *movedOutInput) (*movedOutOutput, error) {
			since := time.Now().AddDate(0, 0, -in.Days)
			out, err := s.st.ListMovedOut(ctx, upper(in.Prefix), since)
			if err != nil {
				return nil, mapErr(err)
			}
			return &movedOutOutput{Body: out}, nil
		})
	s.registerTypes(api)
	s.registerStatuses(api)
}

func (s *server) registerTypes(api huma.API) {
	tags := []string{"task-types"}
	huma.Register(api, huma.Operation{OperationID: "list-task-types", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/task-types", Summary: "List task types", Tags: tags},
		func(ctx context.Context, in *prefixInput) (*typesOutput, error) {
			ts, err := s.st.ListTaskTypes(ctx, upper(in.Prefix))
			if err != nil {
				return nil, mapErr(err)
			}
			if ts == nil {
				ts = []model.TaskType{}
			}
			return &typesOutput{Body: ts}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-task-type", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/task-types", Summary: "Create a task type", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createTypeInput) (*typeOutput, error) {
			t, err := s.st.CreateTaskType(ctx, actorFrom(in.Actor), upper(in.Prefix), in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &typeOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-task-type", Method: http.MethodPatch,
		Path: "/api/v1/task-types/{id}", Summary: "Update a task type", Tags: tags},
		func(ctx context.Context, in *updateTypeInput) (*typeOutput, error) {
			t, err := s.st.UpdateTaskType(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &typeOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "move-task-type", Method: http.MethodPost,
		Path: "/api/v1/task-types/{id}/move", Summary: "Reposition a task type", Tags: tags},
		func(ctx context.Context, in *moveTypeInput) (*typeOutput, error) {
			t, err := s.st.MoveTaskType(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &typeOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-task-type", Method: http.MethodDelete,
		Path: "/api/v1/task-types/{id}", Summary: "Delete a task type", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deleteInput) (*noContent, error) {
			if err := s.st.DeleteTaskType(ctx, actorFrom(in.Actor), in.ID, replacePtr(in.ReplaceWith)); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}

func (s *server) registerStatuses(api huma.API) {
	tags := []string{"statuses"}
	huma.Register(api, huma.Operation{OperationID: "list-statuses", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/statuses", Summary: "List statuses", Tags: tags},
		func(ctx context.Context, in *prefixInput) (*statusesOutput, error) {
			ss, err := s.st.ListStatuses(ctx, upper(in.Prefix))
			if err != nil {
				return nil, mapErr(err)
			}
			if ss == nil {
				ss = []model.Status{}
			}
			return &statusesOutput{Body: ss}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-status", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/statuses", Summary: "Create a status", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createStatusInput) (*statusOutput, error) {
			st, err := s.st.CreateStatus(ctx, actorFrom(in.Actor), upper(in.Prefix), in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &statusOutput{Body: st}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-status", Method: http.MethodPatch,
		Path: "/api/v1/statuses/{id}", Summary: "Update a status", Tags: tags},
		func(ctx context.Context, in *updateStatusInput) (*statusOutput, error) {
			st, err := s.st.UpdateStatus(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &statusOutput{Body: st}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "move-status", Method: http.MethodPost,
		Path: "/api/v1/statuses/{id}/move", Summary: "Reposition a status", Tags: tags},
		func(ctx context.Context, in *moveStatusInput) (*statusOutput, error) {
			st, err := s.st.MoveStatus(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &statusOutput{Body: st}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-status", Method: http.MethodDelete,
		Path: "/api/v1/statuses/{id}", Summary: "Delete a status", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deleteInput) (*noContent, error) {
			if err := s.st.DeleteStatus(ctx, actorFrom(in.Actor), in.ID, replacePtr(in.ReplaceWith)); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}
