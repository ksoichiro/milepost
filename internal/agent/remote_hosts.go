package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/store"
)

// SessionLaunch asks a runner to start the host of a session.
type SessionLaunch struct {
	SessionID string `json:"session_id"`
	// Dir is where the agent works. It must exist: a worktree can have been
	// removed since the session last ran.
	Dir string `json:"dir,omitempty"`
	// Token is filled in when a runner claims the job. The queue never stores
	// it.
	Token string `json:"token,omitempty"`
}

// HostSet starts and stops the hosts of a runner. Hosts outlive the runner's
// process, so each is written down with its process ID and start time. Only a
// process that still has both is ever signalled: a process ID alone can have
// been given to another program.
type HostSet struct {
	// Dir holds one file per host.
	Dir string
	// Files is where the hosts keep their spools, logs and plugin copies. It is
	// not shared with a server on the same machine, whose sessions Live does not
	// know.
	Files string
	Spawn func(in SessionLaunch) (HostProcess, error)
	// StartTime returns when a process started, or "" when there is none. Nil
	// asks ps.
	StartTime func(pid int) (string, error)
	// Signal is syscall.Kill unless a test replaces it.
	Signal func(pid int, sig syscall.Signal) error
	// Grace is how long a host may take to exit, DefaultStopGrace when 0.
	Grace time.Duration

	// turn is held by one launch or stop at a time. mu guards the files, so
	// that Live does not wait for a host to exit.
	turn, mu sync.Mutex
	// swept is when the old files were last looked for, in Unix nanoseconds.
	swept atomic.Int64
}

// hostRecord is the file of a host.
type hostRecord struct {
	PID     int    `json:"pid"`
	Started string `json:"started"`
}

const hostPoll = 100 * time.Millisecond

func psStarted(pid int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	// The text is compared later, so it must not depend on the zone or locale.
	cmd.Env = append(cmd.Environ(), "LC_ALL=C", "TZ=UTC")
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && len(exit.Stderr) == 0 {
		// ps found no such process.
		return "", nil
	}
	return strings.TrimSpace(string(out)), err
}

func (h *HostSet) started(pid int) (string, error) {
	if h.StartTime != nil {
		return h.StartTime(pid)
	}
	return psStarted(pid)
}

// file returns the path of a session's record. The ID comes from the server,
// so it is checked before it becomes a file name.
func (h *HostSet) file(sessionID string) (string, error) {
	if _, err := ulid.ParseStrict(sessionID); err != nil {
		return "", fmt.Errorf("%w: session ID %q", store.ErrInvalid, sessionID)
	}
	return filepath.Join(h.Dir, sessionID+".json"), nil
}

// live returns the record at path when its process still runs, else nil. It
// removes the record of one that is gone. An error means that it could not be
// told.
func (h *HostSet) live(path string) (*hostRecord, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r hostRecord
	if json.Unmarshal(b, &r) == nil && r.PID > 0 && r.Started != "" {
		now, err := h.started(r.PID)
		if err != nil {
			return nil, fmt.Errorf("look for the host process: %w", err)
		}
		if now == r.Started {
			return &r, nil
		}
	}
	return nil, os.Remove(path)
}

// Launch starts the host of a session, after ending one that still runs.
func (h *HostSet) Launch(ctx context.Context, in SessionLaunch) error {
	path, err := h.file(in.SessionID)
	if err != nil {
		return err
	}
	if in.Dir != "" && !isDir(in.Dir) {
		return fmt.Errorf("%w: %s is not on this machine", store.ErrNotFound, in.Dir)
	}
	h.turn.Lock()
	defer h.turn.Unlock()
	if err := h.stop(ctx, path); err != nil {
		return err
	}
	if err := os.MkdirAll(h.Dir, 0o700); err != nil {
		return err
	}
	proc, err := h.Spawn(in)
	if err != nil {
		return err
	}
	rec := hostRecord{PID: proc.PID}
	if rec.Started, err = h.started(proc.PID); err == nil && rec.Started == "" {
		err = errors.New("it exited at once")
	}
	if err == nil {
		var b []byte
		if b, err = json.Marshal(rec); err == nil {
			h.mu.Lock()
			err = os.WriteFile(path, b, 0o600)
			h.mu.Unlock()
		}
	}
	if err != nil {
		// Without its record it could never be stopped. The spawner's handle is
		// safe to use, since this process is the parent.
		if proc.Signal != nil {
			_ = proc.Signal(syscall.SIGTERM)
		}
		return fmt.Errorf("start the agent host: %w", err)
	}
	return nil
}

// Stop ends the host of a session. One that is already gone is fine.
func (h *HostSet) Stop(ctx context.Context, sessionID string) error {
	path, err := h.file(sessionID)
	if err != nil {
		return err
	}
	h.turn.Lock()
	defer h.turn.Unlock()
	return h.stop(ctx, path)
}

func (h *HostSet) stop(ctx context.Context, path string) error {
	grace := h.Grace
	if grace <= 0 {
		grace = DefaultStopGrace
	}
	kill := h.Signal
	if kill == nil {
		kill = syscall.Kill
	}
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		r, err := h.live(path)
		if err != nil || r == nil {
			return err
		}
		if err := kill(r.PID, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("stop the agent host: %w", err)
		}
		for deadline := time.Now().Add(grace); time.Now().Before(deadline); {
			if r, err := h.live(path); err != nil || r == nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(hostPoll):
			}
		}
	}
	if r, err := h.live(path); err != nil || r == nil {
		return err
	}
	return errors.New("the agent host did not exit")
}

// Live returns the sessions whose host runs.
func (h *HostSet) Live() ([]string, error) {
	out := []string{}
	files, err := os.ReadDir(h.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		path, err := h.file(id)
		if !ok || err != nil {
			continue
		}
		r, err := h.live(path)
		if err != nil {
			// Not known to be gone: reporting it as gone would end the session.
			slog.Warn("runner: could not look at an agent host", "session", id, "err", err)
		}
		if r != nil || err != nil {
			out = append(out, id)
		}
	}
	return out, nil
}

const filesInterval = time.Hour

func (h *HostSet) keepFiles(retention time.Duration) {
	now, last := time.Now(), h.swept.Load()
	if now.Sub(time.Unix(0, last)) < filesInterval || !h.swept.CompareAndSwap(last, now.UnixNano()) {
		return
	}
	go func() {
		if err := h.RemoveOldFiles(now.Add(-retention)); err != nil {
			slog.Warn("runner: could not remove old agent session files", "err", err)
		}
	}()
}

// RemoveOldFiles removes the files of the sessions that have no host here and
// wrote nothing since cutoff. The runner does not know whether a session is
// finished. One that goes on later starts with an empty spool and is numbered
// after what the server has.
func (h *HostSet) RemoveOldFiles(cutoff time.Time) error {
	if h.Files == "" {
		return nil
	}
	newest := map[string]time.Time{}
	paths := map[string][]string{}
	add := func(dir string, take func(os.DirEntry) (string, bool)) error {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			id, ok := take(e)
			if _, err := h.file(id); !ok || err != nil {
				continue
			}
			fi, err := e.Info()
			if err != nil {
				// Unknown, so the session's files stay.
				newest[id] = time.Now()
				continue
			}
			if fi.ModTime().After(newest[id]) {
				newest[id] = fi.ModTime()
			}
			paths[id] = append(paths[id], filepath.Join(dir, e.Name()))
		}
		return nil
	}
	// Held to the end, so that no host starts on files that are being removed.
	h.turn.Lock()
	defer h.turn.Unlock()
	err := errors.Join(
		add(h.Files, func(e os.DirEntry) (string, bool) {
			id, rest, _ := strings.Cut(e.Name(), ".")
			return id, e.Type().IsRegular() && slices.Contains(sessionFileSuffixes, "."+rest)
		}),
		add(filepath.Join(h.Files, "plugin"), func(e os.DirEntry) (string, bool) { return e.Name(), e.IsDir() }),
		add(filepath.Join(h.Files, "ask-chat"), func(e os.DirEntry) (string, bool) { return e.Name(), e.IsDir() }))
	if err != nil {
		return err
	}
	live, err := h.Live()
	if err != nil {
		return err
	}
	var errs []error
	for id, files := range paths {
		if !newest[id].Before(cutoff) || slices.Contains(live, id) {
			continue
		}
		for _, f := range files {
			errs = append(errs, os.RemoveAll(f))
		}
	}
	return errors.Join(errs...)
}
