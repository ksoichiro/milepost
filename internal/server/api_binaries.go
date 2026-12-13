package server

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/model"
)

type binariesOutput struct{ Body *model.BinariesStatus }

func binariesBody(infos []binaries.Info) *model.BinariesStatus {
	out := &model.BinariesStatus{Binaries: make([]model.BinaryStatus, 0, len(infos))}
	for _, i := range infos {
		out.Binaries = append(out.Binaries, model.BinaryStatus{
			Name: i.Name, Available: i.Available, Path: i.Path, Version: i.Version,
			VersionError: i.VersionError, Reason: i.Reason, DetectedAt: i.DetectedAt,
		})
	}
	return out
}

func (s *server) registerBinaries(api huma.API) {
	tags := []string{"binaries"}
	huma.Register(api, huma.Operation{OperationID: "get-binaries", Method: http.MethodGet,
		Path: "/api/v1/binaries", Summary: "Report the claude and codex binaries the server found", Tags: tags,
		Errors: []int{http.StatusServiceUnavailable}},
		func(context.Context, *struct{}) (*binariesOutput, error) {
			if s.binaries == nil {
				return nil, huma.Error503ServiceUnavailable("binary detection is not configured")
			}
			return &binariesOutput{Body: binariesBody(s.binaries.Snapshot())}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "detect-binaries", Method: http.MethodPost,
		Path: "/api/v1/binaries/detect", Summary: "Detect claude and codex again and use what is found for new Refine runs and agent sessions", Tags: tags,
		Errors: []int{http.StatusServiceUnavailable}},
		func(ctx context.Context, _ *struct{}) (*binariesOutput, error) {
			if s.binaries == nil {
				return nil, huma.Error503ServiceUnavailable("binary detection is not configured")
			}
			return &binariesOutput{Body: binariesBody(s.binaries.Detect(ctx))}, nil
		})
}
