package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

// The query parameters carry no enum or minimum so that the store's own
// validation decides between 400 (bad filter) and 422 (bad sort or limit).
type listTasksInput struct {
	Q      string `query:"q" doc:"Filter query, e.g. 'status:todo priority:P0 login'"`
	Sort   string `query:"sort" doc:"Sort key"`
	Cursor string `query:"cursor" doc:"Opaque cursor from a previous page's next_cursor"`
	Limit  int    `query:"limit" doc:"Page size; 0 uses the default"`
}

type searchInput struct {
	Q     string `query:"q" doc:"Search query: filter terms plus free text"`
	Limit int    `query:"limit" doc:"Maximum hits; 0 uses the default"`
}

type listTasksOutput struct{ Body *model.Page[model.Task] }
type searchOutput struct{ Body model.SearchResponse }

func (s *server) registerList(api huma.API) {
	huma.Register(api, huma.Operation{OperationID: "list-tasks", Method: http.MethodGet,
		Path: "/api/v1/tasks", Summary: "List tasks with a filter query", Tags: []string{"tasks"}},
		func(ctx context.Context, in *listTasksInput) (*listTasksOutput, error) {
			page, err := s.st.ListTasks(ctx, model.ListOptions{Query: in.Q, Sort: in.Sort, Cursor: in.Cursor, Limit: in.Limit})
			if err != nil {
				return nil, mapErr(err)
			}
			if page.Items == nil {
				page.Items = []model.Task{}
			}
			return &listTasksOutput{Body: page}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "search-tasks", Method: http.MethodGet,
		Path: "/api/v1/search", Summary: "Full-text search with snippets", Tags: []string{"tasks"}},
		func(ctx context.Context, in *searchInput) (*searchOutput, error) {
			hits, err := s.st.SearchTasks(ctx, in.Q, in.Limit)
			if err != nil {
				return nil, mapErr(err)
			}
			if hits == nil {
				hits = []model.SearchHit{}
			}
			return &searchOutput{Body: model.SearchResponse{Hits: hits}}, nil
		})
}
