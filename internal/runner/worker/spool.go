package worker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ksoichiro/milepost/internal/model"
)

// ErrRunning means another process uses the same state directory.
var ErrRunning = errors.New("a runner is already running on this machine")

// spool keeps results on disk until the server has accepted them, so that a
// result outlives a lost connection and the end of this process.
type spool struct {
	dir  string
	lock *os.File
}

type spooled struct {
	JobID  string                `json:"job_id"`
	Report model.RunnerJobReport `json:"report"`
}

// openSpool takes the directory for this process.
func openSpool(dir string) (*spool, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create runner state directory: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the directory is the runner's own
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrRunning
		}
		return nil, fmt.Errorf("lock %s: %w", dir, err)
	}
	return &spool{dir: dir, lock: f}, nil
}

func (s *spool) close() { _ = s.lock.Close() }

func (s *spool) path(jobID string) string { return filepath.Join(s.dir, "result-"+jobID+".json") }

func (s *spool) put(r spooled) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp := s.path(r.JobID) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(r.JobID))
}

func (s *spool) remove(jobID string) error {
	err := os.Remove(s.path(jobID))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// list returns what an earlier process could not deliver. A file that cannot
// be read is set aside: it must not keep the runner from starting.
func (s *spool) list() ([]spooled, error) {
	files, err := filepath.Glob(filepath.Join(s.dir, "result-*.json"))
	if err != nil {
		return nil, err
	}
	var out []spooled
	for _, f := range files {
		b, err := os.ReadFile(f) //nolint:gosec // listed from the runner's own directory
		if err != nil {
			return nil, err
		}
		var r spooled
		if json.Unmarshal(b, &r) != nil || s.path(r.JobID) != f || strings.ContainsRune(r.JobID, filepath.Separator) {
			if err := os.Rename(f, f+".bad"); err != nil {
				return nil, err
			}
			continue
		}
		out = append(out, r)
	}
	return out, nil
}
