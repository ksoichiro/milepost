package preview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"syscall"
	"time"
)

// Alive reports whether a process with this pid exists. EPERM still means it
// exists (owned by someone else).
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Running reports whether the preview process is alive and its server answers
// at the preview's own base path. A bare TCP dial is not enough: after a
// reboot the recorded pid may belong to an unrelated process and any listener
// may hold the port, but only a milepost server started with this name answers 200
// at /<name>/api/v1/health.
func (e Entry) Running() bool {
	if !validName(e.Name) || !Alive(e.PID) {
		return false
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/%s/api/v1/health", e.Port, e.Name)
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Stop sends SIGTERM, waits up to grace for the process to exit, then sends
// SIGKILL. A process that is already gone is not an error.
func Stop(pid int, grace time.Duration) error {
	if !Alive(pid) {
		return nil
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !Alive(pid) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	return nil
}
