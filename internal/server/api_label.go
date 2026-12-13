package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type createLabelInput struct {
	Actor  string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Prefix string `path:"prefix" doc:"Project prefix (case-insensitive)"`
	Body   model.CreateLabelInput
}

type updateLabelInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.UpdateLabelInput
}

type deleteLabelInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
}

type labelOutput struct{ Body *model.Label }
type labelsOutput struct{ Body []model.LabelSummary }

func (s *server) registerLabels(api huma.API) {
	tags := []string{"labels"}
	huma.Register(api, huma.Operation{OperationID: "list-labels", Method: http.MethodGet,
		Path: "/api/v1/projects/{prefix}/labels", Summary: "List labels", Tags: tags},
		func(ctx context.Context, in *prefixInput) (*labelsOutput, error) {
			ls, err := s.st.ListLabelSummaries(ctx, upper(in.Prefix))
			if err != nil {
				return nil, mapErr(err)
			}
			return &labelsOutput{Body: ls}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-label", Method: http.MethodPost,
		Path: "/api/v1/projects/{prefix}/labels", Summary: "Create a label", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createLabelInput) (*labelOutput, error) {
			l, err := s.st.CreateLabel(ctx, actorFrom(in.Actor), upper(in.Prefix), in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &labelOutput{Body: l}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-label", Method: http.MethodPatch,
		Path: "/api/v1/labels/{id}", Summary: "Update a label", Tags: tags},
		func(ctx context.Context, in *updateLabelInput) (*labelOutput, error) {
			l, err := s.st.UpdateLabel(ctx, actorFrom(in.Actor), in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &labelOutput{Body: l}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-label", Method: http.MethodDelete,
		Path: "/api/v1/labels/{id}", Summary: "Delete a label and remove it from its tasks", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deleteLabelInput) (*noContent, error) {
			if err := s.st.DeleteLabel(ctx, actorFrom(in.Actor), in.ID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}
