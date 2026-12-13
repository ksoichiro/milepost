package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type createWorkKindInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	Body  model.CreateWorkKindInput
}

type updateWorkKindInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
	Body  model.UpdateWorkKindInput
}

type deleteWorkKindInput struct {
	Actor string `header:"X-Milepost-Actor" doc:"Who is making the change; defaults to unknown"`
	ID    string `path:"id"`
}

type workKindOutput struct{ Body *model.WorkKind }
type workKindsOutput struct{ Body model.WorkKindsResponse }

func (s *server) registerWorkKinds(api huma.API) {
	tags := []string{"work-kinds"}
	huma.Register(api, huma.Operation{OperationID: "list-work-kinds", Method: http.MethodGet,
		Path: "/api/v1/work-kinds", Summary: "List the work kinds and the built-in presets", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*workKindsOutput, error) {
			ks, err := s.st.ListWorkKinds(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			return &workKindsOutput{Body: model.WorkKindsResponse{WorkKinds: ks, Presets: model.WorkKindPresets}}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-work-kind", Method: http.MethodPost,
		Path: "/api/v1/work-kinds", Summary: "Create a work kind", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createWorkKindInput) (*workKindOutput, error) {
			k, err := s.st.CreateWorkKind(ctx, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &workKindOutput{Body: k}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-work-kind", Method: http.MethodPatch,
		Path: "/api/v1/work-kinds/{id}", Summary: "Update a work kind; a new name is written to the projects that use it", Tags: tags},
		func(ctx context.Context, in *updateWorkKindInput) (*workKindOutput, error) {
			k, err := s.st.UpdateWorkKind(ctx, in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &workKindOutput{Body: k}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-work-kind", Method: http.MethodDelete,
		Path: "/api/v1/work-kinds/{id}", Summary: "Delete a work kind and remove it from the projects that use it", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deleteWorkKindInput) (*noContent, error) {
			if err := s.st.DeleteWorkKind(ctx, in.ID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}
