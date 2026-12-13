package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type listRefineAnalysesInput struct {
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
}

type startRefineAnalysisInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.CreateRefineAnalysisInput
}

type updateRefineSuggestionInput struct {
	ID   string `path:"id" doc:"Refine suggestion ID"`
	Body model.UpdateRefineSuggestionInput
}

type refineAnalysesOutput struct{ Body []model.RefineAnalysis }
type refineAnalysisOutput struct{ Body *model.RefineAnalysis }
type refineSuggestionOutput struct{ Body *model.RefineSuggestion }

func (s *server) registerRefineAnalysis(api huma.API) {
	tags := []string{"refine"}
	huma.Register(api, huma.Operation{OperationID: "list-refine-analyses", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/refine-analyses", Summary: "List the newest refine analyses of a project with their suggestions", Tags: tags},
		func(ctx context.Context, in *listRefineAnalysesInput) (*refineAnalysesOutput, error) {
			as, err := s.st.ListRefineAnalyses(ctx, upper(in.Prefix))
			if err != nil {
				return nil, mapErr(err)
			}
			return &refineAnalysesOutput{Body: as}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "start-refine-analysis", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/refine-analyses", Summary: "Analyse past refine blanks and propose instructions", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *startRefineAnalysisInput) (*refineAnalysisOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			days, runs := 0, 0
			if in.Body.PeriodDays != nil {
				days = *in.Body.PeriodDays
			}
			if in.Body.MaxRuns != nil {
				runs = *in.Body.MaxRuns
			}
			a, err := s.refine.StartAnalysis(ctx, actorFrom(in.Actor), upper(in.Prefix), model.AnalysisManual, days, runs)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			return &refineAnalysisOutput{Body: a}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-refine-suggestion", Method: http.MethodPatch,
		Path: "/api/v1/refine-suggestions/{id}", Summary: "Approve, reject or edit a refine suggestion", Tags: tags},
		func(ctx context.Context, in *updateRefineSuggestionInput) (*refineSuggestionOutput, error) {
			x, err := s.st.UpdateRefineSuggestion(ctx, in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &refineSuggestionOutput{Body: x}, nil
		})
}
