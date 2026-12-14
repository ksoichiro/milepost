package preview

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Both probes shell out to ps and lsof, which is enough on macOS (the only
// platform milepost-preview supports). They are variables so tests can fake them.
var (
	procStartTime = psStartTime
	pidListensOn  = lsofListens
)

// Owned reports whether the recorded pid is the server this preview started,
// so it is safe to stop. A healthy server is always owned. A server that is
// alive but does not answer health (stuck in startup or shutdown, a frozen
// listener) is owned only when two checks pass that do not need it to talk:
// the process began no later than StartedAt (a recycled pid starts after it),
// and the pid still holds the preview's port. Requiring both keeps an
// unrelated process from being killed because of a stale registry entry.
func (e Entry) Owned() bool {
	if !validName(e.Name) || !Alive(e.PID) {
		return false
	}
	if e.Running() {
		return true
	}
	// A zero StartedAt means the entry never finished starting, so there is
	// nothing to compare the process start time with.
	if e.StartedAt.IsZero() || e.Port <= 0 {
		return false
	}
	started, err := procStartTime(e.PID)
	if err != nil || started.After(e.StartedAt) {
		return false
	}
	return pidListensOn(e.PID, e.Port)
}

// psStartTime returns when the process started. ps prints local time with
// one-second resolution, which is why StartedAt (recorded after the health
// check, so later than the real start) is the upper bound used above.
func psStartTime(pid int) (time.Time, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ps", "-o", "lstart=", "-p", strconv.Itoa(pid))
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return time.Time{}, err
	}
	return time.ParseInLocation("Mon Jan _2 15:04:05 2006", strings.TrimSpace(string(out)), time.Local)
}

// lsofListens reports whether the pid has a TCP listening socket on port.
func lsofListens(pid, port int) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-p", strconv.Itoa(pid),
		"-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fp").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "p"+strconv.Itoa(pid))
}
