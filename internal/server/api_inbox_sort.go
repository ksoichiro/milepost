package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type inboxSortTaskInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID such as MOD-42"`
}

type projectInboxSortsInput struct {
	Prefix string `path:"prefix" doc:"Project prefix"`
}

type inboxSortsOutput struct{ Body []model.InboxSort }
type inboxSortOutput struct{ Body *model.InboxSort }

func (s *server) registerInboxSort(api huma.API) {
	tags := []string{"inbox"}
	huma.Register(api, huma.Operation{OperationID: "list-task-inbox-sorts", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}/inbox-sorts", Summary: "Get the newest inbox sort of a task (a list of zero or one)", Tags: tags},
		func(ctx context.Context, in *inboxSortTaskInput) (*inboxSortsOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			x, err := s.st.LatestInboxSort(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			out := []model.InboxSort{}
			if x != nil {
				out = append(out, *x)
			}
			return &inboxSortsOutput{Body: out}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "start-inbox-sort", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/inbox-sorts", Summary: "Ask an AI to rewrite an inbox task and move it to the project it belongs to", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *inboxSortTaskInput) (*inboxSortOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			x, err := s.refine.StartSort(ctx, actorFrom(in.Actor), id)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			return &inboxSortOutput{Body: x}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "list-project-inbox-sorts", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/inbox-sorts", Summary: "Get the newest inbox sort of every task in a project that has one", Tags: tags},
		func(ctx context.Context, in *projectInboxSortsInput) (*inboxSortsOutput, error) {
			list, err := s.st.ListInboxSorts(ctx, in.Prefix)
			if err != nil {
				return nil, mapErr(err)
			}
			return &inboxSortsOutput{Body: list}, nil
		})
}
