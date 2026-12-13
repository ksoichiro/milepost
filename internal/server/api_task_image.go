package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// defaultImageGrace is how long an uploaded image that no description or
// comment names yet is kept. The owner may still be writing the text it
// belongs to.
const defaultImageGrace = time.Hour

type taskImageUploadInput struct {
	ID      string `path:"id" doc:"Task display ID (case-insensitive)"`
	RawBody []byte
}

type taskImageInput struct {
	ID    string `path:"id" doc:"Task display ID (case-insensitive)"`
	Image string `path:"image" doc:"Image id"`
}

// taskImageGate returns the task image store, or 503 when the server has none.
func (s *server) taskImageGate() (*images.Store, error) {
	if s.taskImages == nil {
		return nil, huma.Error503ServiceUnavailable("task images are not configured")
	}
	return s.taskImages, nil
}

// mapTaskImageErr turns image store errors into the errors the API maps.
func mapTaskImageErr(err error) error {
	switch {
	case errors.Is(err, images.ErrUnsupported), errors.Is(err, images.ErrTooLarge), errors.Is(err, images.ErrInvalidID):
		return mapErr(fmt.Errorf("%w: %s", store.ErrInvalid, err))
	case errors.Is(err, images.ErrNotFound):
		return mapErr(fmt.Errorf("%w: %s", store.ErrNotFound, err))
	}
	return mapErr(err)
}

// requireImages checks that every id names an image uploaded to the task, so a
// write cannot reference another task's file or one that does not exist.
func (s *server) requireImages(taskID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	imgs, err := s.taskImageGate()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !imgs.Has(taskID, id) {
			return mapErr(fmt.Errorf("%w: unknown image %q", store.ErrInvalid, id))
		}
	}
	return nil
}

// sweepTaskImages removes the task's image files that no description or
// comment owns and that are older than the grace period. The grace protects
// uploads that no write has named yet, so files in released (images a write
// has just let go of) are removed at once. A failure is logged, because the
// write that called it has already succeeded.
func (s *server) sweepTaskImages(ctx context.Context, taskID string, released ...string) {
	if s.taskImages == nil {
		return
	}
	files, err := s.taskImages.List(taskID)
	if err != nil {
		slog.Warn("list task images", "task", taskID, "err", err)
		return
	}
	if len(files) == 0 {
		return
	}
	ref, err := s.st.ReferencedImageIDs(ctx, taskID)
	if err != nil {
		slog.Warn("list referenced task images", "task", taskID, "err", err)
		return
	}
	grace := s.imageGrace
	if grace <= 0 {
		grace = defaultImageGrace
	}
	for _, f := range files {
		if ref[f.ID] || (time.Since(f.ModTime) < grace && !slices.Contains(released, f.ID)) {
			continue
		}
		if err := s.taskImages.Remove(taskID, f.ID); err != nil {
			slog.Warn("remove task image", "task", taskID, "image", f.ID, "err", err)
		}
	}
}

func (s *server) registerTaskImages(api huma.API) {
	tags := []string{"tasks"}
	huma.Register(api, huma.Operation{OperationID: "upload-task-image", Method: http.MethodPost,
		Path: "/api/v1/tasks/{id}/images", Summary: "Upload an image to attach to the description or a comment", Tags: tags,
		Description: "The body is the image itself (PNG, JPEG, GIF or WebP, up to 3.5 MB). The type is detected " +
			"from the bytes, whatever Content-Type says. The image belongs to nothing until image_ids of a task " +
			"or comment write names it, and is removed after an hour if none does.",
		RequestBody: &huma.RequestBody{Content: map[string]*huma.MediaType{
			"application/octet-stream": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}},
		MaxBodyBytes: agentImageUploadLimit},
		func(ctx context.Context, in *taskImageUploadInput) (*agentImageUploadOutput, error) {
			imgs, err := s.taskImageGate()
			if err != nil {
				return nil, err
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			taskID, err := s.st.TaskIDOf(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			info, err := imgs.Save(taskID, in.RawBody)
			if err != nil {
				return nil, mapTaskImageErr(err)
			}
			return &agentImageUploadOutput{Body: agentImageInfo{ID: info.ID, MediaType: info.MediaType, Size: info.Size}}, nil
		})

	huma.Register(api, huma.Operation{OperationID: "get-task-image", Method: http.MethodGet,
		Path: "/api/v1/tasks/{id}/images/{image}", Summary: "An image attached to the description or a comment", Tags: tags,
		Responses: map[string]*huma.Response{"200": {Description: "The image", Content: map[string]*huma.MediaType{
			"image/*": {Schema: &huma.Schema{Type: "string", Format: "binary"}}}}}},
		func(ctx context.Context, in *taskImageInput) (*agentImageOutput, error) {
			imgs, err := s.taskImageGate()
			if err != nil {
				return nil, err
			}
			id, err := parseID(in.ID)
			if err != nil {
				return nil, err
			}
			taskID, err := s.st.TaskIDOf(ctx, id)
			if err != nil {
				return nil, mapErr(err)
			}
			data, mediaType, err := imgs.Open(taskID, in.Image)
			if err != nil {
				return nil, mapTaskImageErr(err)
			}
			// The id is a content hash, so the bytes behind it never change.
			return &agentImageOutput{ContentType: mediaType, CacheControl: "private, max-age=31536000, immutable", NoSniff: "nosniff", Body: data}, nil
		})
}

// attachImageData fills Data of every image in the snapshot from the files.
// An image whose file is gone keeps no data and imports as a row only.
func (s *server) attachImageData(snap *model.Snapshot) {
	if s.taskImages == nil {
		return
	}
	fill := func(taskID string, imgs []model.Image) {
		for i := range imgs {
			if data, _, err := s.taskImages.Open(taskID, imgs[i].ID); err == nil {
				imgs[i].Data = data
			}
		}
	}
	for pi := range snap.Projects {
		for ti := range snap.Projects[pi].Tasks {
			t := &snap.Projects[pi].Tasks[ti]
			fill(t.ID, t.Images)
			for ci := range t.Comments {
				fill(t.ID, t.Comments[ci].Images)
			}
		}
	}
}

// checkImageData rejects snapshot image data that does not match its id, so
// nothing is written for a damaged or hand-edited snapshot.
func checkImageData(snap *model.Snapshot) error {
	check := func(imgs []model.Image) error {
		for _, im := range imgs {
			if len(im.Data) == 0 {
				continue
			}
			sum := sha256.Sum256(im.Data)
			if len(im.ID) < 64 || im.ID[:64] != hex.EncodeToString(sum[:]) || len(im.Data) > images.MaxBytes ||
				images.MediaType(im.ID) == "" {
				return mapErr(fmt.Errorf("%w: image %q does not match its data", store.ErrInvalid, im.ID))
			}
		}
		return nil
	}
	for _, p := range snap.Projects {
		for _, t := range p.Tasks {
			if err := check(t.Images); err != nil {
				return err
			}
			for _, c := range t.Comments {
				if err := check(c.Images); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// writeImageData stores the image files of an imported snapshot. Import only
// runs on an empty database, so any image directory already on disk belongs
// to a task that is gone or replaced by one of the snapshot. They are removed
// first, or they would stay for good.
func (s *server) writeImageData(snap *model.Snapshot) error {
	if s.taskImages == nil {
		return nil
	}
	stale, err := s.taskImages.Sessions()
	if err != nil {
		return fmt.Errorf("list task image directories: %w", err)
	}
	for _, sid := range stale {
		if err := s.taskImages.RemoveSession(sid); err != nil {
			return fmt.Errorf("remove task images %s: %w", sid, err)
		}
	}
	save := func(taskID string, imgs []model.Image) error {
		for _, im := range imgs {
			if len(im.Data) == 0 {
				continue
			}
			if _, err := s.taskImages.Save(taskID, im.Data); err != nil {
				return fmt.Errorf("save image %s: %w", filepath.Base(im.ID), err)
			}
		}
		return nil
	}
	for _, p := range snap.Projects {
		for _, t := range p.Tasks {
			if err := save(t.ID, t.Images); err != nil {
				return err
			}
			for _, c := range t.Comments {
				if err := save(t.ID, c.Images); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
