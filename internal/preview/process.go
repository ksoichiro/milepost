package preview

import (
	"errors"
	"net"
	"strconv"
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

// Running reports whether the preview process is alive and accepting TCP
// connections. The dial guards against a recycled pid that now belongs to an
// unrelated process.
func (e Entry) Running() bool {
	if !Alive(e.PID) {
		return false
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(e.Port)), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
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
