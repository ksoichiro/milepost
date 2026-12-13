package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/store"
)

// checkPendingImages validates the ids of images attached to a first prompt
// against the project's pending directory and returns them without repeats.
func (m *Manager) checkPendingImages(projectID string, ids []string) ([]string, error) {
	ids = uniqueIDs(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > MaxMessageImages {
		return nil, fmt.Errorf("%w: at most %d images per message", store.ErrInvalid, MaxMessageImages)
	}
	for _, id := range ids {
		if images.MediaType(id) == "" || m.cfg.PendingImages == nil || !m.cfg.PendingImages.Has(projectID, id) {
			return nil, fmt.Errorf("%w: unknown image %q", store.ErrInvalid, id)
		}
	}
	return ids, nil
}

// adoptPendingImages moves the images of a first prompt into the new session's
// directory, where the host fetches them. It runs before the host starts.
func (m *Manager) adoptPendingImages(projectID, sessionID string, ids []string) error {
	for _, id := range uniqueIDs(ids) {
		if err := m.cfg.Images.Adopt(m.cfg.PendingImages, projectID, sessionID, id); err != nil {
			return fmt.Errorf("attach image %s to the first message: %w", id, err)
		}
	}
	return nil
}

// SavePendingImage stores an image the owner attaches to a first prompt of the
// project, before any session exists. An unsupported type or a too large image
// is store.ErrInvalid.
func (m *Manager) SavePendingImage(ctx context.Context, prefix string, data []byte) (images.Info, error) {
	p, err := m.st.GetProject(ctx, prefix)
	if err != nil {
		return images.Info{}, err
	}
	if m.cfg.PendingImages == nil {
		return images.Info{}, errImagesUnavailable
	}
	info, err := m.cfg.PendingImages.Save(p.ID, data)
	return info, mapImageErr(err)
}

// removePendingImages removes the images attached to a first prompt that was
// never sent. The grace period leaves time to type the question.
func (m *Manager) removePendingImages(maxAge time.Duration) {
	if m.cfg.PendingImages == nil {
		return
	}
	dirs, err := m.cfg.PendingImages.Sessions()
	if err != nil {
		slog.Warn("list pending agent images", "err", err)
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, dir := range dirs {
		files, err := m.cfg.PendingImages.List(dir)
		if err != nil {
			continue
		}
		left := len(files)
		for _, f := range files {
			if f.ModTime.Before(cutoff) {
				if err := m.cfg.PendingImages.Remove(dir, f.ID); err != nil {
					slog.Warn("remove pending agent image", "project", dir, "err", err)
					continue
				}
				left--
			}
		}
		if left == 0 {
			_ = m.cfg.PendingImages.RemoveSession(dir)
		}
	}
}

// pendingImageGrace is how long an image attached to a first prompt may wait
// for it to be sent.
const pendingImageGrace = time.Hour

// imageRefs checks the ids against the session's own directory, so a message
// cannot reference another session's image or a path.
func (m *Manager) imageRefs(sessionID string, imageIDs []string) ([]stream.ImageRef, error) {
	refs := make([]stream.ImageRef, len(imageIDs))
	for i, id := range imageIDs {
		mt := images.MediaType(id)
		if mt == "" || m.cfg.Images == nil || !m.cfg.Images.Has(sessionID, id) {
			return nil, fmt.Errorf("%w: unknown image %q", store.ErrInvalid, id)
		}
		refs[i] = stream.ImageRef{ID: id, MediaType: mt}
	}
	return refs, nil
}

// uniqueIDs drops repeated ids, keeping the first of each in order.
func uniqueIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// MaxMessageImages is how many images one message may carry.
const MaxMessageImages = 5

// errImagesUnavailable is returned when the manager has no image store.
var errImagesUnavailable = errors.New("agent images are not configured")

// SaveImage stores an image the owner attached to a message of the session.
// An unsupported type or a too large image is store.ErrInvalid.
func (m *Manager) SaveImage(sessionID string, data []byte) (images.Info, error) {
	if _, err := m.st.GetAgentSession(context.Background(), sessionID); err != nil {
		return images.Info{}, err
	}
	if m.cfg.Images == nil {
		return images.Info{}, errImagesUnavailable
	}
	info, err := m.cfg.Images.Save(sessionID, data)
	return info, mapImageErr(err)
}

// OpenImage returns the bytes and media type of a stored image of the session.
func (m *Manager) OpenImage(sessionID, id string) ([]byte, string, error) {
	if _, err := m.st.GetAgentSession(context.Background(), sessionID); err != nil {
		return nil, "", err
	}
	if m.cfg.Images == nil {
		return nil, "", errImagesUnavailable
	}
	data, mt, err := m.cfg.Images.Open(sessionID, id)
	return data, mt, mapImageErr(err)
}

// mapImageErr turns image store errors into the store errors the API maps.
func mapImageErr(err error) error {
	switch {
	case errors.Is(err, images.ErrUnsupported), errors.Is(err, images.ErrTooLarge), errors.Is(err, images.ErrInvalidID):
		return fmt.Errorf("%w: %s", store.ErrInvalid, err)
	case errors.Is(err, images.ErrNotFound):
		return fmt.Errorf("%w: %s", store.ErrNotFound, err)
	}
	return err
}
