package server

import (
	"context"
	"log/slog"
	"net/http"
	"reflect"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type healthOutput struct {
	Body struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
}

type backupOutput struct {
	Body struct {
		Path string `json:"path"`
	}
}

func (s *server) registerData(api huma.API, version string) {
	huma.Register(api, huma.Operation{
		OperationID: "health",
		Method:      "GET",
		Path:        healthPath,
		Summary:     "Health check",
		Tags:        []string{"system"},
	}, func(context.Context, *struct{}) (*healthOutput, error) {
		out := &healthOutput{}
		out.Body.Status = "ok"
		out.Body.Version = version
		return out, nil
	})

	tags := []string{"data"}
	// Both bodies are streams, so Huma cannot derive their schema.
	registry := api.OpenAPI().Components.Schemas
	document := func() map[string]*huma.MediaType {
		return map[string]*huma.MediaType{"application/json": {Schema: registry.Schema(reflect.TypeOf(model.Snapshot{}), true, "")}}
	}
	huma.Register(api, huma.Operation{OperationID: "export-data", Method: http.MethodGet,
		Path: "/api/v1/data/export", Summary: "Export the whole database as a snapshot", Tags: tags,
		Responses: map[string]*huma.Response{"200": {Description: "OK", Content: document()}}},
		func(ctx context.Context, _ *struct{}) (*huma.StreamResponse, error) {
			return s.exportSnapshot(ctx)
		})
	huma.Register(api, huma.Operation{OperationID: "import-data", Method: http.MethodPost,
		Path: "/api/v1/data/import", Summary: "Import a snapshot into an empty database", Tags: tags,
		DefaultStatus: http.StatusNoContent},
		func(ctx context.Context, in *importInput) (*noContent, error) {
			if err := s.importSnapshot(ctx, registry, in.ctx); err != nil {
				return nil, err
			}
			return &noContent{}, nil
		})
	// Set after the registration: Huma reads and validates the body of an
	// operation that has a request schema then.
	api.OpenAPI().Paths["/api/v1/data/import"].Post.RequestBody = &huma.RequestBody{Required: true, Content: document()}
	huma.Register(api, huma.Operation{OperationID: "backup-data", Method: http.MethodPost,
		Path: "/api/v1/data/backup", Summary: "Write a consistent copy of the database to the backup directory", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*backupOutput, error) {
			if s.backupDir == "" {
				slog.Error("backup requested but no backup directory is configured")
				return nil, huma.Error500InternalServerError("internal server error")
			}
			p, err := s.st.Backup(ctx, s.backupDir)
			if err != nil {
				return nil, mapErr(err)
			}
			// The new backup is already on disk, so a failed prune only
			// leaves old copies behind until the next run.
			if s.pruneBackups != nil {
				if err := s.pruneBackups(); err != nil {
					slog.Warn("prune backups", "err", err)
				}
			}
			out := &backupOutput{}
			out.Body.Path = p
			return out, nil
		})
}
