package preview

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"
)

func startSleep(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Reap the child so a killed process does not linger as a zombie that
	// still answers signal 0.
	go func() { _ = cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return cmd.Process.Pid
}

func TestStop(t *testing.T) {
	pid := startSleep(t)
	if !Alive(pid) {
		t.Fatal("child not alive")
	}
	start := time.Now()
	if err := Stop(pid, 2*time.Second); err != nil {
		t.Fatal(err)
	}
	if Alive(pid) {
		t.Error("still alive after Stop")
	}
	if time.Since(start) > 2*time.Second {
		t.Error("Stop exceeded the grace period")
	}
	if err := Stop(pid, time.Second); err != nil {
		t.Errorf("Stop on gone pid: %v", err)
	}
}

func TestRunning(t *testing.T) {
	if (Entry{Name: "a", PID: 999999, Port: 1}).Running() {
		t.Error("dead pid reported running")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/a/api/v1/health" {
			http.NotFound(w, r)
		}
	}))
	port := backendPort(t, srv)
	e := Entry{Name: "a", PID: os.Getpid(), Port: port}
	if !e.Running() {
		t.Error("live pid with a healthy preview reported not running")
	}
	// Same listener, but it does not serve this name's health endpoint.
	if (Entry{Name: "b", PID: os.Getpid(), Port: port}).Running() {
		t.Error("foreign listener reported running")
	}
	if (Entry{PID: os.Getpid(), Port: port}).Running() {
		t.Error("nameless entry reported running")
	}
	srv.Close()
	if e.Running() {
		t.Error("live pid with closed port reported running")
	}
}

func fakeOwnership(t *testing.T, started time.Time, listens bool) {
	t.Helper()
	oldStart, oldListen := procStartTime, pidListensOn
	procStartTime = func(int) (time.Time, error) { return started, nil }
	pidListensOn = func(int, int) bool { return listens }
	t.Cleanup(func() { procStartTime, pidListensOn = oldStart, oldListen })
}

// A server that is alive but does not answer health is still the preview's own
// when it began before StartedAt and holds the port.
func TestOwnedHungServer(t *testing.T) {
	now := time.Now()
	hung := Entry{Name: "a", PID: os.Getpid(), Port: 1, StartedAt: now}

	fakeOwnership(t, now.Add(-time.Minute), true)
	if !hung.Owned() {
		t.Error("hung server with matching start time and port not owned")
	}
	fakeOwnership(t, now.Add(time.Minute), true)
	if hung.Owned() {
		t.Error("process started after StartedAt (recycled pid) reported owned")
	}
	fakeOwnership(t, now.Add(-time.Minute), false)
	if hung.Owned() {
		t.Error("process not holding the port reported owned")
	}
	fakeOwnership(t, now.Add(-time.Minute), true)
	if (Entry{Name: "a", PID: os.Getpid(), Port: 1}).Owned() {
		t.Error("entry without StartedAt reported owned")
	}
	if (Entry{Name: "a", PID: 999999, Port: 1, StartedAt: now}).Owned() {
		t.Error("dead pid reported owned")
	}
}

// The real probes must agree with the OS for this very process.
func TestOwnershipProbes(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	port := backendPort(t, srv)
	started, err := procStartTime(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if started.After(time.Now()) || time.Since(started) > 24*time.Hour {
		t.Errorf("implausible start time %v", started)
	}
	if !pidListensOn(os.Getpid(), port) {
		t.Error("own listener not detected")
	}
	if pidListensOn(startSleep(t), port) {
		t.Error("other process reported as listener")
	}
}
