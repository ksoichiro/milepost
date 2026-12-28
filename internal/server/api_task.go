package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

type taskIDInput struct {
	ID string `path:"id" doc:"Task display ID, e.g. MOD-12 (case-insensitive)"`
}

type createTaskInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Agent  string `header:"X-Milepost-Agent" doc:"Set by agent sessions"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.CreateTaskInput
}

type updateTaskInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Agent string `header:"X-Milepost-Agent" doc:"Set by agent sessions"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  model.UpdateTaskInput
}

type deleteTaskInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
}

type deleteTaskOutput struct {
	Body model.DeleteTaskResult
}

type moveTaskInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  model.MoveInput
}

type moveTaskToProjectInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive); an old ID of a moved task works too"`
	Body  model.MoveTaskToProjectInput
}

type moveTaskToProjectOutput struct {
	Body *model.MoveTaskToProjectResult
}

type addCommentInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  model.CreateCommentInput
}

type updateCommentInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Comment ID"`
	Body  model.UpdateCommentInput
}

type deleteCommentInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Comment ID"`
}

type linkInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  model.RelationInput
}

type unlinkInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Other string `path:"other" doc:"Other task display ID (case-insensitive)"`
	Kind  string `query:"kind" doc:"related (default), blocks, blocked_by, duplicates or duplicated_by, from the point of view of the task in the path"`
}

type linkPullRequestInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  model.LinkPullRequestInput
}

type refreshPullRequestsInput struct {
	ID string `path:"id" doc:"Task display ID (case-insensitive)"`
}

type unlinkPullRequestInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	PRID  string `path:"pr_id" doc:"Pull request ID"`
}

type recordBranchInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Body  model.RecordBranchInput
}

type removeBranchInput struct {
	Actor    string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID       string `path:"id" doc:"Task display ID (case-insensitive)"`
	BranchID string `path:"branch_id" doc:"Recorded branch ID"`
}

// linkPullRequestOutput carries a per-call status because the same operation
// answers 201 when the pull request is new and 200 when it was updated.
type linkPullRequestOutput struct {
	Status int
	Body   *model.TaskDetail
}

type taskOutput struct{ Body *model.Task }
type taskDetailOutput struct{ Body *model.TaskDetail }
type commentOutput struct{ Body *model.Comment }
type commentsOutput struct{ Body []model.Comment }

type tasksOutput struct{ Body []model.Task }

// parseID maps a path display ID to the store type; a bad ID is a 422.
func parseID(s string) (model.DisplayID, error) {
	id, err := model.ParseDisplayID(s)
	if err != nil {
		return model.DisplayID{}, mapErr(fmt.Errorf("%w: %v", store.ErrInvalid, err))
	}
	return id, nil
}

// polishAgentBody rewrites, in place, the open-question labels of a body an
// agent wrote, so each reads alone in the Open questions list. Writes by the
// owner (web UI, CLI with their own actor) are left as typed. A failed check
// leaves the body as it was.
func (s *server) polishAgentBody(ctx context.Context, actor, agentHeader, prefix, title string, body *string) {
	if s.refine == nil || body == nil || isHumanActor(actor, agentHeader) {
		return
	}
	lang := ""
	if p, err := s.st.GetProject(ctx, prefix); err == nil && p.RefineLanguage != nil {
		lang = *p.RefineLanguage
	}
	*body = s.refine.CheckTaskBlanks(ctx, prefix, lang, title, *body)
}

func (s *server) registerTasks(api huma.API) {
	tags := []string{"tasks"}
	huma.Register(api, huma.Operation{OperationID: "create-task", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/tasks", Summary: "Create a task", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createTaskInput) (*taskOutput, error) {
			s.polishAgentBody(ctx, actorFrom(in.Actor), in.Agent, upper(in.Prefix), in.Body.Title, in.Body.Body)
			t, err := s.st.CreateTask(ctx, actorFrom(in.Actor), upper(in.Prefix), in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &taskOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-task", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}", Summary: "Get a task with its relations, comments and activity", Tags: tags},
		func(ctx context.Context, in *taskIDInput) (*taskDetailOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			d, err := s.st.GetTask(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			return &taskDetailOutput{Body: d}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "list-descendants", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}/descendants", Summary: "List every task below a task", Tags: tags,
		Description: "Children, their children and so on, in any project. Depth first, siblings in rank " +
			"order. Build the tree from parent_id."},
		func(ctx context.Context, in *taskIDInput) (*tasksOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			ts, err := s.st.Descendants(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			return &tasksOutput{Body: ts}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-task", Method: http.MethodPatch,
		Path: "/api/v1/tasks/{id}", Summary: "Update a task", Tags: tags},
		func(ctx context.Context, in *updateTaskInput) (*taskOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			if in.Body.ImageIDs != nil && len(*in.Body.ImageIDs) > 0 {
				taskID, err := s.st.TaskIDOf(ctx, id)
				if err != nil {
					return nil, mapErr(err)
				}
				if err := s.requireImages(taskID, *in.Body.ImageIDs); err != nil {
					return nil, err
				}
			}
			if in.Body.Body != nil && !isHumanActor(actorFrom(in.Actor), in.Agent) && s.refine != nil {
				title := ""
				if in.Body.Title != nil {
					title = *in.Body.Title
				} else if d, err := s.st.GetTask(ctx, id); err == nil {
					title = d.Title
				}
				s.polishAgentBody(ctx, actorFrom(in.Actor), in.Agent, id.Prefix, title, in.Body.Body)
			}
			closes := false
			if s.agent != nil && in.Body.Status != nil {
				if closes, err = s.agent.CheckClose(ctx, id, *in.Body.Status, in.Body.StopSessions); err != nil {
					return nil, mapErr(err)
				}
			}
			t, err := s.st.UpdateTask(ctx, actorFrom(in.Actor), id, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			if closes && t.StatusCategory.IsFinished() {
				s.agent.StartCloseCleanup(ctx, actorFrom(in.Actor), id, in.Body.StopSessions)
			}
			if in.Body.ImageIDs != nil {
				s.sweepTaskImages(ctx, t.ID)
			}
			return &taskOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-task", Method: http.MethodDelete,
		Path: "/api/v1/tasks/{id}", Summary: "Delete a task", Tags: tags,
		Description: "Stops the task's agent sessions and removes their worktrees first. Worktrees that " +
			"could not be removed (uncommitted changes, or the agent did not stop) are listed in kept_worktrees. " +
			"A task with an agent turn in progress is not deleted (409)."},
		func(ctx context.Context, in *deleteTaskInput) (*deleteTaskOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			taskID, idErr := s.st.TaskIDOf(ctx, id)
			res := model.DeleteTaskResult{KeptWorktrees: []string{}}
			if s.agent != nil {
				res, err = s.agent.DeleteTask(ctx, actorFrom(in.Actor), id)
			} else {
				err = s.st.DeleteTask(ctx, actorFrom(in.Actor), id)
			}
			if err != nil {
				return nil, mapErr(err)
			}
			if idErr == nil && s.taskImages != nil {
				if err := s.taskImages.RemoveSession(taskID); err != nil {
					slog.Warn("remove task images", "task", taskID, "err", err)
				}
			}
			return &deleteTaskOutput{Body: res}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "move-task", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/move", Summary: "Reposition a task", Tags: tags},
		func(ctx context.Context, in *moveTaskInput) (*taskOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			t, err := s.st.MoveTask(ctx, actorFrom(in.Actor), id, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &taskOutput{Body: t}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "move-task-to-project", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/project", Summary: "Move a task to another project",
		Description: "The task gets the next number in the target project. Its old display ID keeps resolving. " +
			"Type, status and labels are matched by name, the milestone is cleared; changes lists what the move changed.",
		Tags: tags},
		func(ctx context.Context, in *moveTaskToProjectInput) (*moveTaskToProjectOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			if err := s.allowTargetProject(ctx, in.Body.Project); err != nil {
				return nil, mapErr(err)
			}
			res, err := s.st.MoveTaskToProject(ctx, actorFrom(in.Actor), id, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &moveTaskToProjectOutput{Body: res}, nil
		})
	s.registerComments(api)
	s.registerRelations(api)
	s.registerPullRequests(api)
	s.registerBranches(api)
}

func (s *server) registerComments(api huma.API) {
	tags := []string{"comments"}
	huma.Register(api, huma.Operation{OperationID: "list-comments", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}/comments", Summary: "List comments", Tags: tags},
		func(ctx context.Context, in *taskIDInput) (*commentsOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			cs, err := s.st.ListComments(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			if cs == nil {
				cs = []model.Comment{}
			}
			return &commentsOutput{Body: cs}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "add-comment", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/comments", Summary: "Add a comment", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *addCommentInput) (*commentOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			if len(in.Body.ImageIDs) > 0 {
				taskID, err := s.st.TaskIDOf(ctx, id)
				if err != nil {
					return nil, mapErr(err)
				}
				if err := s.requireImages(taskID, in.Body.ImageIDs); err != nil {
					return nil, err
				}
			}
			c, err := s.st.AddComment(ctx, actorFrom(in.Actor), id, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &commentOutput{Body: c}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-comment", Method: http.MethodPatch,
		Path: "/api/v1/comments/{id}", Summary: "Edit a comment", Tags: tags},
		func(ctx context.Context, in *updateCommentInput) (*commentOutput, error) {
			if in.Body.ImageIDs != nil && len(*in.Body.ImageIDs) > 0 {
				taskID, err := s.st.TaskIDOfComment(ctx, in.ID)
				if err != nil {
					return nil, mapErr(err)
				}
				if err := s.requireImages(taskID, *in.Body.ImageIDs); err != nil {
					return nil, err
				}
			}
			c, err := s.st.EditComment(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			if in.Body.ImageIDs != nil {
				s.sweepTaskImages(ctx, c.TaskID)
			}
			return &commentOutput{Body: c}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-comment", Method: http.MethodDelete,
		Path: "/api/v1/comments/{id}", Summary: "Delete a comment", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deleteCommentInput) (*noContent, error) {
			taskID, idErr := s.st.TaskIDOfComment(ctx, in.ID)
			var owned []string
			if idErr == nil {
				owned, _ = s.st.CommentImageIDs(ctx, in.ID)
			}
			if err := s.st.DeleteComment(ctx, actorFrom(in.Actor), in.ID); err != nil {
				return nil, mapErr(err)
			}
			if idErr == nil {
				s.sweepTaskImages(ctx, taskID, owned...)
			}
			return &noContent{}, nil
		})
}

func (s *server) registerRelations(api huma.API) {
	tags := []string{"relations"}
	huma.Register(api, huma.Operation{OperationID: "link-tasks", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/relations", Summary: "Link two tasks", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *linkInput) (*noContent, error) {
			a, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			b, err := parseID(in.Body.Other)
			if err != nil {
				return nil, err
			}
			if err := s.st.LinkTasks(ctx, actorFrom(in.Actor), a, b, kindOrDefault(in.Body.Kind)); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "unlink-tasks", Method: http.MethodDelete,
		Path: "/api/v1/tasks/{id}/relations/{other}", Summary: "Unlink two tasks", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *unlinkInput) (*noContent, error) {
			a, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			b, err := parseID(in.Other)
			if err != nil {
				return nil, err
			}
			if err := s.st.UnlinkTasks(ctx, actorFrom(in.Actor), a, b, kindOrDefault(in.Kind)); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}

func kindOrDefault(k string) string {
	if k == "" {
		return "related"
	}
	return k
}

// checkPullRequestsSoon starts a background check of the task's pull requests
// with the given URLs. It does nothing without a watcher.
func (s *server) checkPullRequestsSoon(d *model.TaskDetail, urls ...string) {
	if s.prwatch == nil {
		return
	}
	for _, u := range urls {
		norm, _, err := store.NormalizePRURL(u)
		if err != nil {
			continue
		}
		for _, pr := range d.PullRequests {
			if pr.URL == norm {
				s.prwatch.CheckSoon(pr.ID)
			}
		}
	}
}

func (s *server) registerPullRequests(api huma.API) {
	tags := []string{"pull-requests"}
	huma.Register(api, huma.Operation{OperationID: "link-pull-request", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/pull-requests", Summary: "Record a pull request on a task", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *linkPullRequestInput) (*linkPullRequestOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			created, err := s.st.LinkPullRequest(ctx, actorFrom(in.Actor), id, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			d, err := s.st.GetTask(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			s.checkPullRequestsSoon(d, in.Body.URL)
			status := http.StatusOK
			if created {
				status = http.StatusCreated
			}
			return &linkPullRequestOutput{Status: status, Body: d}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "refresh-pull-requests", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/pull-requests/refresh", Summary: "Check a task's pull requests on GitHub now", Tags: tags},
		func(ctx context.Context, in *refreshPullRequestsInput) (*taskDetailOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			d, err := s.st.GetTask(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			if s.prwatch == nil || len(d.PullRequests) == 0 {
				return &taskDetailOutput{Body: d}, nil
			}
			s.prwatch.Refresh(ctx, d.PullRequests)
			d, err = s.st.GetTask(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			return &taskDetailOutput{Body: d}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "unlink-pull-request", Method: http.MethodDelete,
		Path: "/api/v1/tasks/{id}/pull-requests/{pr_id}", Summary: "Remove a pull request from a task", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *unlinkPullRequestInput) (*noContent, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			if err := s.st.UnlinkPullRequest(ctx, actorFrom(in.Actor), id, in.PRID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}

type projectBranchesOutput struct{ Body *model.ProjectBranches }

type projectBranchesInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Cursor string `query:"cursor" doc:"Opaque cursor from a previous page's next_cursor"`
	Limit  int    `query:"limit" doc:"Page size, at most 100; 0 uses the default of 20"`
}

type branchGraphOutput struct{ Body *model.BranchGraph }

type branchGraphInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Limit  int    `query:"limit" doc:"Commits to read, at most 3000; 0 uses the default of 300"`
}

type mergedOutput struct{ Body *model.MergedList }

type mergedInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	From   string `query:"from" doc:"First day (YYYY-MM-DD, server time zone), inclusive; empty uses to, or the last 7 days including today when both are empty"`
	To     string `query:"to" doc:"Last day (YYYY-MM-DD, server time zone), inclusive; empty uses from, or the last 7 days including today when both are empty"`
	SHA    string `query:"sha" doc:"Merge commit SHA; when from and to are empty, the range is the day of this commit"`
}

type mergedReviewInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	SHA    string `path:"sha" doc:"Merge commit SHA, full or abbreviated"`
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
}

type putMergedReviewInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	SHA    string `path:"sha" doc:"Merge commit SHA, full or abbreviated"`
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Body   model.PutMergedReviewInput
}

type mergedReviewOutput struct{ Body *model.MergedReview }

type preventionDraftInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	SHA    string `path:"sha" doc:"Merge commit SHA, full or abbreviated"`
	Note   string `query:"note" maxLength:"10000" doc:"The owner's note on the problem, put in the draft body"`
}

type preventionDraftOutput struct{ Body *model.PreventionDraft }

func (s *server) registerBranches(api huma.API) {
	tags := []string{"branches"}
	huma.Register(api, huma.Operation{OperationID: "put-merged-review", Method: http.MethodPut,
		Path: "/api/v1/projects/{prefix}/merged/{sha}/review", Tags: tags,
		Summary: "Mark a merge commit of a project's main branch as ok or problem"},
		func(ctx context.Context, in *putMergedReviewInput) (*mergedReviewOutput, error) {
			r, err := s.st.PutMergedReview(ctx, actorFrom(in.Actor), upper(in.Prefix), in.SHA, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &mergedReviewOutput{Body: r}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-merged-review", Method: http.MethodDelete,
		Path: "/api/v1/projects/{prefix}/merged/{sha}/review", Tags: tags, DefaultStatus: http.StatusNoContent,
		Summary: "Remove the mark from a merge commit of a project's main branch"},
		func(ctx context.Context, in *mergedReviewInput) (*noContent, error) {
			if err := s.st.DeleteMergedReview(ctx, actorFrom(in.Actor), upper(in.Prefix), in.SHA); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-merged-prevention-draft", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/merged/{sha}/prevention-draft", Tags: tags,
		Summary: "Draft a task that would prevent a problem found in a merge commit; creates nothing"},
		func(ctx context.Context, in *preventionDraftInput) (*preventionDraftOutput, error) {
			language := ""
			if s.refine != nil {
				language = s.refine.Language()
			}
			d, err := s.st.MergedPreventionDraft(ctx, upper(in.Prefix), in.SHA, in.Note, language)
			if err != nil {
				return nil, mapErr(err)
			}
			return &preventionDraftOutput{Body: d}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "list-project-merged", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/merged", Tags: tags,
		Summary: "List the merge commits of a project's main branch in a date range, riskiest first"},
		func(ctx context.Context, in *mergedInput) (*mergedOutput, error) {
			l, err := s.st.ProjectMerged(ctx, upper(in.Prefix), in.From, in.To, in.SHA)
			if err != nil {
				return nil, mapErr(err)
			}
			return &mergedOutput{Body: l}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-project-branch-graph", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/branches/graph", Tags: tags,
		Summary: "Get the commit graph of a project's local branches with the branches as labels"},
		func(ctx context.Context, in *branchGraphInput) (*branchGraphOutput, error) {
			g, err := s.st.ProjectBranchGraph(ctx, upper(in.Prefix), in.Limit)
			if err != nil {
				return nil, mapErr(err)
			}
			return &branchGraphOutput{Body: g}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "list-project-branches", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/branches", Tags: tags,
		Summary: "List the branches of a project's repository with their base, merge state and tasks"},
		func(ctx context.Context, in *projectBranchesInput) (*projectBranchesOutput, error) {
			b, err := s.st.ListProjectBranches(ctx, upper(in.Prefix), in.Cursor, in.Limit)
			if err != nil {
				return nil, mapErr(err)
			}
			return &projectBranchesOutput{Body: b}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "record-branch", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/branches", Summary: "Record a branch on a task", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *recordBranchInput) (*linkPullRequestOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			created, err := s.st.RecordBranch(ctx, actorFrom(in.Actor), id, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			d, err := s.st.GetTask(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			// Like pull requests: 201 for a new record, 200 when it was updated.
			status := http.StatusOK
			if created {
				status = http.StatusCreated
			}
			return &linkPullRequestOutput{Status: status, Body: d}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "remove-branch", Method: http.MethodDelete,
		Path: "/api/v1/tasks/{id}/branches/{branch_id}", Summary: "Remove a recorded branch from a task", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *removeBranchInput) (*noContent, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			if err := s.st.RemoveBranch(ctx, actorFrom(in.Actor), id, in.BranchID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}
