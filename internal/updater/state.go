// Package updater updates the production milepost binary from the Web UI. The
// server only writes a request and reads a status in a shared directory; a
// separate process does the work (milepost updater, started by launchd or
// systemd), because the restart kills the server and nothing in it could judge
// the health check afterward.
package updater

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// State is the step the updater is in.
type State string

const (
	StateIdle        State = "idle"
	StateDownloading State = "downloading"
	StateChecking    State = "checking"
	StateBackingUp   State = "backing_up"
	StateSwapping    State = "swapping"
	StateVerifying   State = "verifying"
	StateRollingBack State = "rolling_back"
	StateSucceeded   State = "succeeded"
	StateFailed      State = "failed"
	StateRolledBack  State = "rolled_back"
)

// Final reports whether no update is running in this state.
func (s State) Final() bool {
	switch s {
	case StateIdle, StateSucceeded, StateFailed, StateRolledBack:
		return true
	}
	return false
}

// Status is the content of status.json.
type Status struct {
	State       State      `json:"state"`
	SHA         string     `json:"sha,omitempty"`
	FromVersion string     `json:"from_version,omitempty"`
	ToVersion   string     `json:"to_version,omitempty"`
	Message     string     `json:"message,omitempty"`
	StartedAt   *time.Time `json:"started_at,omitempty"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
}

// Request is the content of request.json.
type Request struct {
	SHA         string    `json:"sha"`
	RequestedBy string    `json:"requested_by"`
	RequestedAt time.Time `json:"requested_at"`
}

var (
	// ErrBusy means an update is running or already requested.
	ErrBusy = errors.New("an update is already running or requested")
	// ErrNotFound means the log does not exist.
	ErrNotFound = errors.New("not found")
)

func statusPath(dir string) string  { return filepath.Join(dir, "status.json") }
func requestPath(dir string) string { return filepath.Join(dir, "request.json") }

// LogDir is where the output of each update is kept.
func LogDir(dir string) string { return filepath.Join(dir, "logs") }

// ReadStatus returns the stored status. A missing or half-written file is
// idle: the server must not fail because the updater has never run.
func ReadStatus(dir string) Status {
	b, err := os.ReadFile(statusPath(dir))
	if err != nil {
		return Status{State: StateIdle}
	}
	var st Status
	if err := json.Unmarshal(b, &st); err != nil || st.State == "" {
		return Status{State: StateIdle}
	}
	return st
}

// WriteStatus replaces status.json atomically.
func WriteStatus(dir string, st Status) error { return writeJSON(statusPath(dir), st) }

// WriteRequest records an update request. It returns ErrBusy while the status
// is not final or an earlier request has not been picked up.
func WriteRequest(dir string, req Request) error {
	if !ReadStatus(dir).State.Final() {
		return ErrBusy
	}
	// O_EXCL closes the window between two requests arriving together.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(req)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(requestPath(dir), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return ErrBusy
	}
	if err != nil {
		return err
	}
	_, werr := f.Write(append(b, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(requestPath(dir))
	}
	return werr
}

// ReadRequest returns the pending request, if any.
func ReadRequest(dir string) (Request, bool) {
	b, err := os.ReadFile(requestPath(dir))
	if err != nil {
		return Request{}, false
	}
	var req Request
	if err := json.Unmarshal(b, &req); err != nil {
		return Request{}, false
	}
	return req, true
}

// RemoveRequest deletes the pending request.
func RemoveRequest(dir string) error {
	if err := os.Remove(requestPath(dir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ListLogs returns the log names, newest first.
func ListLogs(dir string) []string {
	entries, _ := os.ReadDir(LogDir(dir))
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".log") {
			names = append(names, strings.TrimSuffix(e.Name(), ".log"))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	return names
}

// ReadLog returns a log's text. The name must be one ListLogs returns, so a
// path never reaches the file system.
func ReadLog(dir, name string) (string, error) {
	for _, n := range ListLogs(dir) {
		if n == name {
			b, err := os.ReadFile(filepath.Join(LogDir(dir), n+".log"))
			return string(b), err
		}
	}
	return "", ErrNotFound
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(b, '\n'))
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp.Name())
		return werr
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}
