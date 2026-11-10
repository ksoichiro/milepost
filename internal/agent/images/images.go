// Package images stores the images a user attaches to an agent message or to
// a task.
//
// Files live under <dataDir>/agent-images/<session id>/<image id> (or
// <dataDir>/task-images/<task id>/<image id>), where the image id is the
// SHA-256 of the bytes plus the extension of the detected type. The media type
// and the file name therefore follow from the id alone. The first path part
// is called "session" in this package for both kinds.
package images

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// MaxBytes is the raw size limit of one image. Base64 inflates it by a third,
// which keeps the encoded form under the 5 MB the Claude API accepts.
const MaxBytes = 3670016

var (
	ErrUnsupported = errors.New("images: unsupported image type")
	ErrTooLarge    = errors.New("images: image too large")
	ErrInvalidID   = errors.New("images: invalid image id")
	ErrNotFound    = errors.New("images: image not found")
)

// idPattern is the only shape of id that reaches the filesystem, so a request
// can never name a path outside the session directory.
var idPattern = regexp.MustCompile(`^[0-9a-f]{64}\.(png|jpg|gif|webp)$`)

var mediaTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// MediaType returns the media type an image id's extension stands for, or ""
// when id is not a valid image id.
func MediaType(id string) string {
	if !idPattern.MatchString(id) {
		return ""
	}
	return mediaTypes[filepath.Ext(id)]
}

// Info describes a stored image.
type Info struct {
	ID        string
	MediaType string
	Size      int
}

// Store keeps image files under a data directory.
type Store struct {
	root string
}

// New returns a Store rooted at <dataDir>/agent-images.
func New(dataDir string) *Store {
	return &Store{root: filepath.Join(dataDir, "agent-images")}
}

// NewTaskStore returns a Store rooted at <dataDir>/task-images, where the
// "session" is a task's ULID.
func NewTaskStore(dataDir string) *Store {
	return &Store{root: filepath.Join(dataDir, "task-images")}
}

// NewPendingStore returns a Store rooted at <dataDir>/agent-images-pending,
// where the "session" is a project's ID. It holds the images attached to a
// first prompt before the session that will own them exists. They move to the
// session's directory when it starts; the rest is swept by age.
func NewPendingStore(dataDir string) *Store {
	return &Store{root: filepath.Join(dataDir, "agent-images-pending")}
}

// detect reports the file extension for data, or "" when the type is not
// accepted. SVG is refused on purpose: it can carry script.
func detect(data []byte) string {
	if len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")) {
		return ".webp"
	}
	switch http.DetectContentType(data) {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	}
	return ""
}

func (s *Store) sessionDir(sid string) (string, error) {
	if sid == "" || sid == "." || sid == ".." || strings.ContainsAny(sid, `/\`) {
		return "", ErrInvalidID
	}
	return filepath.Join(s.root, sid), nil
}

// Save stores data for the session. Saving the same bytes again returns the
// same Info and leaves the existing file alone.
func (s *Store) Save(sid string, data []byte) (Info, error) {
	if len(data) > MaxBytes {
		return Info{}, ErrTooLarge
	}
	ext := detect(data)
	if ext == "" {
		return Info{}, ErrUnsupported
	}
	dir, err := s.sessionDir(sid)
	if err != nil {
		return Info{}, err
	}
	sum := sha256.Sum256(data)
	info := Info{ID: hex.EncodeToString(sum[:]) + ext, MediaType: mediaTypes[ext], Size: len(data)}
	path := filepath.Join(dir, info.ID)
	if _, err := os.Stat(path); err == nil {
		// Refresh the age so a sweep of unowned files, which goes by it, cannot
		// remove an image that was just uploaded again.
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		return info, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Info{}, err
	}
	// Write to a temp file and rename so a reader never sees a partial image.
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return Info{}, err
	}
	// After a successful rename the temp name is gone and this is a no-op.
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return Info{}, err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return Info{}, err
	}
	if err := tmp.Close(); err != nil {
		return Info{}, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return Info{}, err
	}
	return info, nil
}

// Open returns the bytes and media type of an image of the session.
func (s *Store) Open(sid, id string) ([]byte, string, error) {
	if !idPattern.MatchString(id) {
		return nil, "", ErrInvalidID
	}
	dir, err := s.sessionDir(sid)
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(filepath.Join(dir, id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	return data, mediaTypes[filepath.Ext(id)], nil
}

// Has reports whether the session has an image with this id.
func (s *Store) Has(sid, id string) bool {
	if !idPattern.MatchString(id) {
		return false
	}
	dir, err := s.sessionDir(sid)
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(dir, id))
	return err == nil
}

// RemoveSession deletes every image of the session. A session without images
// is not an error.
func (s *Store) RemoveSession(sid string) error {
	dir, err := s.sessionDir(sid)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Sessions lists the sessions that have a directory, whatever they hold.
func (s *Store) Sessions() ([]string, error) {
	entries, err := os.ReadDir(s.root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// Remove deletes one image of the session. A missing image is not an error.
func (s *Store) Remove(sid, id string) error {
	if !idPattern.MatchString(id) {
		return ErrInvalidID
	}
	dir, err := s.sessionDir(sid)
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, id)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// File is an image file of a session with its last write time.
type File struct {
	ID      string
	ModTime time.Time
}

// List returns the image files of the session. A session without a directory
// has none. Temp files of a write in progress are not images and are skipped.
func (s *Store) List(sid string) ([]File, error) {
	dir, err := s.sessionDir(sid)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []File
	for _, e := range entries {
		if !idPattern.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, File{ID: e.Name(), ModTime: info.ModTime()})
	}
	return out, nil
}

// Adopt moves the image id from another store's directory fromSid into this
// store's directory sid. The bytes are checked again by Save, so the id stays
// the same. A missing source is ErrNotFound.
func (s *Store) Adopt(from *Store, fromSid, sid, id string) error {
	data, _, err := from.Open(fromSid, id)
	if err != nil {
		return err
	}
	if _, err := s.Save(sid, data); err != nil {
		return err
	}
	return from.Remove(fromSid, id)
}
