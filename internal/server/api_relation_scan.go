package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type relationScanTaskInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Task display ID such as MOD-42"`
}

type updateRelationCandidateInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id" doc:"Relation candidate ID"`
	Body  model.UpdateRelationCandidateInput
}

type relationScansOutput struct{ Body []model.RelationScan }
type relationScanOutput struct{ Body *model.RelationScan }
type relationCandidateOutput struct{ Body *model.RelationCandidate }

func (s *server) registerRelationScan(api huma.API) {
	tags := []string{"relations"}
	huma.Register(api, huma.Operation{OperationID: "list-relation-scans", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}/relation-scans", Summary: "Get the newest duplicate and related task scan of a task with its candidates (a list of zero or one)", Tags: tags},
		func(ctx context.Context, in *relationScanTaskInput) (*relationScansOutput, error) {
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			sc, err := s.st.LatestRelationScan(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			out := []model.RelationScan{}
			if sc != nil {
				out = append(out, *sc)
			}
			return &relationScansOutput{Body: out}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "start-relation-scan", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/relation-scans", Summary: "Ask an AI which tasks of the project duplicate or relate to a task", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *relationScanTaskInput) (*relationScanOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			sc, err := s.refine.StartRelationScan(ctx, actorFrom(in.Actor), id)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			return &relationScanOutput{Body: sc}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-relation-candidate", Method: http.MethodPatch,
		Path: "/api/v1/relation-candidates/{id}", Summary: "Link, dismiss or reopen a relation candidate", Tags: tags},
		func(ctx context.Context, in *updateRelationCandidateInput) (*relationCandidateOutput, error) {
			c, err := s.st.UpdateRelationCandidate(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &relationCandidateOutput{Body: c}, nil
		})
}
