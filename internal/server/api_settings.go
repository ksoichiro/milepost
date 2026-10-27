package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/fuda/internal/model"
)

type settingsOutput struct{ Body *model.Settings }

type updateSettingsInput struct {
	Actor string `header:"X-Fuda-Actor" doc:"Who is making the change; defaults to unknown"`
	Body  model.UpdateSettingsInput
}

func (s *server) registerSettings(api huma.API) {
	tags := []string{"settings"}
	huma.Register(api, huma.Operation{OperationID: "get-settings", Method: http.MethodGet,
		Path: "/api/v1/settings", Summary: "Read the server settings", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*settingsOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			out, err := s.refine.Settings(ctx)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			return &settingsOutput{Body: out}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "update-settings", Method: http.MethodPatch,
		Path: "/api/v1/settings", Summary: "Change the server settings", Tags: tags},
		func(ctx context.Context, in *updateSettingsInput) (*settingsOutput, error) {
			if s.refine == nil {
				return nil, errRefineNotConfigured()
			}
			out, err := s.refine.UpdateSettings(ctx, actorFrom(in.Actor), in.Body)
			if err != nil {
				return nil, mapRefineErr(err)
			}
			return &settingsOutput{Body: out}, nil
		})
}
