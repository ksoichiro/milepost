package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type createSavedFilterInput struct {
	Body model.CreateSavedFilterInput
}

type updateSavedFilterInput struct {
	ID   string `path:"id"`
	Body model.UpdateSavedFilterInput
}

type deleteSavedFilterInput struct {
	ID string `path:"id"`
}

type savedFilterOutput struct{ Body *model.SavedFilter }
type savedFiltersOutput struct{ Body []model.SavedFilter }

func (s *server) registerSavedFilters(api huma.API) {
	tags := []string{"saved-filters"}
	huma.Register(api, huma.Operation{OperationID: "list-saved-filters", Method: http.MethodGet,
		Path: "/api/v1/saved-filters", Summary: "List the saved task-list filters", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*savedFiltersOutput, error) {
			fs, err := s.st.ListSavedFilters(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			return &savedFiltersOutput{Body: fs}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "create-saved-filter", Method: http.MethodPost,
		Path: "/api/v1/saved-filters", Summary: "Save a task-list filter", Tags: tags,
		DefaultStatus: http.StatusCreated},
		func(ctx context.Context, in *createSavedFilterInput) (*savedFilterOutput, error) {
			f, err := s.st.CreateSavedFilter(ctx, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &savedFilterOutput{Body: f}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-saved-filter", Method: http.MethodPatch,
		Path: "/api/v1/saved-filters/{id}", Summary: "Rename a saved filter or change its query", Tags: tags},
		func(ctx context.Context, in *updateSavedFilterInput) (*savedFilterOutput, error) {
			f, err := s.st.UpdateSavedFilter(ctx, in.ID, in.Body)
			if err != nil {
				return nil, mapErr(err)
			}
			return &savedFilterOutput{Body: f}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "delete-saved-filter", Method: http.MethodDelete,
		Path: "/api/v1/saved-filters/{id}", Summary: "Delete a saved filter", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *deleteSavedFilterInput) (*noContent, error) {
			if err := s.st.DeleteSavedFilter(ctx, in.ID); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
}
