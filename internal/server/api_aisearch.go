package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type startAISearchInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix"`
	Body   model.StartAISearchInput
}

type listAISearchesInput struct {
	Prefix string `path:"prefix" doc:"Project prefix"`
	Limit  int    `query:"limit" minimum:"0" maximum:"200" doc:"Most searches to return, newest first; 50 when unset"`
}

type aiSearchInput struct {
	ID string `path:"id" doc:"AI search ID"`
}

type aiSearchStatsInput struct {
	Prefix string `path:"prefix" doc:"Project prefix"`
	Days   int    `query:"days" minimum:"0" maximum:"365" doc:"Count searches created in the last days days; all when 0 or unset"`
	Limit  int    `query:"limit" minimum:"0" maximum:"1000" doc:"Count at most the newest limit searches; 1000 when 0 or unset"`
}

type aiSearchOutput struct{ Body *model.AISearch }
type aiSearchStatsOutput struct{ Body *model.AISearchStats }
type aiSearchesOutput struct{ Body []model.AISearch }

func (s *server) registerAISearch(api huma.API) {
	tags := []string{"ai-search"}
	huma.Register(api, huma.Operation{OperationID: "start-ai-search", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/ai-searches", Summary: "Ask an AI for the tasks of a project that match a condition in plain words", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *startAISearchInput) (*aiSearchOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			a, err := s.refine.StartAISearch(ctx, actorFrom(in.Actor), in.Prefix, in.Body.Text, in.Body.SavedFilterID)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			return &aiSearchOutput{Body: a}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "list-ai-searches", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/ai-searches", Summary: "List the newest AI searches of a project, without their matches", Tags: tags},
		func(ctx context.Context, in *listAISearchesInput) (*aiSearchesOutput, error) {
			list, err := s.st.ListAISearches(ctx, in.Prefix, in.Limit)
			if err != nil {
				return nil, mapErr(err)
			}
			return &aiSearchesOutput{Body: list}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-ai-search-stats", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/ai-search-stats", Summary: "Sum up the recorded AI searches of a project", Tags: tags},
		func(ctx context.Context, in *aiSearchStatsInput) (*aiSearchStatsOutput, error) {
			st, err := s.st.AISearchStats(ctx, in.Prefix, in.Days, in.Limit)
			if err != nil {
				return nil, mapErr(err)
			}
			return &aiSearchStatsOutput{Body: st}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "get-ai-search", Method: http.MethodGet,
		Path: "/api/v1/ai-searches/{id}", Summary: "Get an AI search with its matches", Tags: tags},
		func(ctx context.Context, in *aiSearchInput) (*aiSearchOutput, error) {
			a, err := s.st.AISearch(ctx, in.ID)
			if err != nil {
				return nil, mapErr(err)
			}
			return &aiSearchOutput{Body: a}, nil
		})
}
