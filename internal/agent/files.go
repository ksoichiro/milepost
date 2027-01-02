package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// MaxFileBytes is the largest file the viewer returns. A design document is a
// few tens of KB; anything bigger is better read in an editor.
const MaxFileBytes = 512 * 1024

// File kinds of a FileContent.
const (
	FileText     = "text"
	FileBinary   = "binary"
	FileImage    = "image"
	FileTooLarge = "too_large"
)

// FileContent is a file of a session's worktree, for the file viewer. Content
// is set for kind "text" (the text) and "image" (the bytes, base64).
type FileContent struct {
	Path      string `json:"path" doc:"The path as asked, relative to the worktree"`
	Kind      string `json:"kind" enum:"text,binary,image,too_large" doc:"text and image carry content; binary and too_large do not"`
	Size      int64  `json:"size" doc:"Size in bytes"`
	Content   string `json:"content" doc:"The file text, or the image bytes in base64 when kind is image; empty otherwise"`
	MediaType string `json:"media_type" doc:"The image media type; empty unless kind is image"`
	Change    string `json:"change" doc:"Status against the session base: A, M, D (content is empty, the diff holds the old lines), R or ? (untracked, every line new); empty when unchanged or not read"`
	Diff      string `json:"diff" doc:"Unified patch against the session base with the whole file as context; empty unless the file is tracked and changed, and when its earlier version is too large"`
}

// ReadFile returns a file of the session's worktree. Only paths inside the
// worktree are readable: the path must be relative, free of "..", and it is
// opened through os.Root, which refuses to follow a link out of the worktree
// (design: file viewer 3.1). An absolute link is refused even when its target
// is inside. A finished session or a removed worktree has nothing to show.
func (m *Manager) ReadFile(ctx context.Context, sessionID, rel string) (FileContent, error) {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return FileContent{}, err
	}
	if a.Kind == model.AgentKindChat {
		return FileContent{}, fmt.Errorf("%w: agent session %s is a chat, it has no worktree", store.ErrInvalid, sessionID)
	}
	pl, there, err := m.worktreeThere(ctx, a)
	if err != nil {
		return FileContent{}, err
	}
	if !there {
		return FileContent{}, fmt.Errorf("%w: the worktree of this session is gone", store.ErrNotFound)
	}
	f, err := pl.worktrees.ReadFile(ctx, a.WorktreePath, rel)
	if errors.Is(err, store.ErrNotFound) {
		if f, ok := readDeletedFile(ctx, pl.worktrees, a, rel); ok {
			return f, nil
		}
	}
	if err != nil || f.Kind != FileText {
		return f, err
	}
	// The diff is an extra: a git failure (a broken worktree, a base that is
	// gone) must not hide a file that was read fine, so it is shown without
	// one. The path is clean here, so it is safe as a git pathspec argument.
	if change, diff, err := pl.worktrees.FileDiff(ctx, a.WorktreePath, a.BaseCommit, f.Path); err != nil {
		slog.Warn("agent file diff failed", "session", sessionID, "path", f.Path, "err", err)
	} else {
		f.Change, f.Diff = change, diff
	}
	return f, nil
}

// readDeletedFile answers for a file the session deleted: there is no content,
// but the patch holds the old lines. ok is false for any other missing file.
func readDeletedFile(ctx context.Context, w WorktreeRunner, a *model.AgentSession, rel string) (f FileContent, ok bool) {
	clean, err := cleanRelPath(rel)
	if err != nil {
		return FileContent{}, false
	}
	status, diff, err := w.FileDiff(ctx, a.WorktreePath, a.BaseCommit, clean)
	if err != nil || status != "D" {
		return FileContent{}, false
	}
	f = FileContent{Path: clean, Kind: FileText, Change: status, Diff: diff}
	switch {
	case diff == "":
		f.Kind = FileTooLarge
	case !strings.Contains(diff, "\n@@ ") && strings.Contains(diff, "\nBinary files "):
		f.Kind, f.Diff = FileBinary, ""
	}
	return f, true
}

func readWorktreeFile(root, rel string) (FileContent, error) {
	clean, err := cleanRelPath(rel)
	if err != nil {
		return FileContent{}, err
	}
	missing := fmt.Errorf("%w: no such file: %s", store.ErrNotFound, clean)
	// os.Root resolves every step, links included, inside the worktree and
	// refuses to leave it, so a link swapped in after a check cannot lead out.
	// A link that leaves is reported like a missing file, so the response does
	// not tell whether its target exists.
	r, err := os.OpenRoot(root)
	if err != nil {
		return FileContent{}, fmt.Errorf("%w: the worktree of this session is gone", store.ErrNotFound)
	}
	defer func() { _ = r.Close() }()
	// O_NONBLOCK keeps a FIFO swapped in for the file from blocking the open.
	f, err := r.OpenFile(clean, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return FileContent{}, missing
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return FileContent{}, missing
	}
	if !fi.Mode().IsRegular() {
		return FileContent{}, fmt.Errorf("%w: %s is not a regular file", store.ErrInvalid, clean)
	}
	out := FileContent{Path: clean, Size: fi.Size()}
	if fi.Size() > MaxFileBytes {
		out.Kind = FileTooLarge
		return out, nil
	}
	// The limit guards against a file that grew since Stat.
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return FileContent{}, err
	}
	if len(data) > MaxFileBytes {
		out.Kind = FileTooLarge
		return out, nil
	}
	// Only raster formats the image upload accepts: SVG can carry script, so it
	// stays text. The type comes from the magic bytes, never the extension.
	if mt := http.DetectContentType(data); isRasterImage(mt) {
		out.Kind, out.MediaType = FileImage, mt
		out.Content = base64.StdEncoding.EncodeToString(data)
		return out, nil
	}
	if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		out.Kind = FileBinary
		return out, nil
	}
	out.Kind, out.Content = FileText, string(data)
	return out, nil
}

func isRasterImage(mediaType string) bool {
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

// cleanRelPath accepts only a plain relative path. The .git entry of a
// worktree is a pointer into the main repository, not project content.
func cleanRelPath(rel string) (string, error) {
	if rel == "" || strings.ContainsRune(rel, 0) {
		return "", fmt.Errorf("%w: path is required", store.ErrInvalid)
	}
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("%w: path must be relative to the worktree", store.ErrInvalid)
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if part == ".." {
			return "", fmt.Errorf("%w: path must not have a parent directory segment", store.ErrInvalid)
		}
	}
	clean := filepath.Clean(rel)
	first, _, _ := strings.Cut(filepath.ToSlash(clean), "/")
	// EqualFold: on a case-insensitive file system .GIT is the same entry.
	if clean == "." || strings.EqualFold(first, ".git") {
		return "", fmt.Errorf("%w: path is not a project file", store.ErrInvalid)
	}
	return clean, nil
}
