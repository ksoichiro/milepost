package server

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

type healthOutput struct {
	Body struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
}

type exportOutput struct{ Body *model.Snapshot }

type importInput struct {
	Body model.Snapshot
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
	huma.Register(api, huma.Operation{OperationID: "export-data", Method: http.MethodGet,
		Path: "/api/v1/data/export", Summary: "Export the whole database as a snapshot", Tags: tags},
		func(ctx context.Context, _ *struct{}) (*exportOutput, error) {
			snap, err := s.st.Export(ctx)
			if err != nil {
				return nil, mapErr(err)
			}
			s.attachImageData(snap)
			return &exportOutput{Body: snap}, nil
		})
	huma.Register(api, huma.Operation{OperationID: "import-data", Method: http.MethodPost,
		Path: "/api/v1/data/import", Summary: "Import a snapshot into an empty database", Tags: tags,
		DefaultStatus: http.StatusNoContent,
		// A snapshot holds every task, comment and activity row, far beyond
		// Huma's 1 MiB default body limit. Task images travel inside it as
		// base64, so an export of many images must still fit.
		MaxBodyBytes: 2 << 30},
		func(ctx context.Context, in *importInput) (*noContent, error) {
			if err := checkImageData(&in.Body); err != nil {
				return nil, err
			}
			if err := s.st.Import(ctx, &in.Body); err != nil {
				return nil, mapErr(err)
			}
			if err := s.writeImageData(&in.Body); err != nil {
				return nil, mapErr(err)
			}
			return &noContent{}, nil
		})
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
