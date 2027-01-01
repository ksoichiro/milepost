package updater

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for a milepost binary: Smoke starts it
// with `server run`, and it answers /api/v1/health on MILEPOST_LISTEN.
func TestMain(m *testing.M) {
	if os.Getenv("MILEPOST_SMOKE_HELPER") == "1" {
		mux := http.NewServeMux()
		mux.HandleFunc("/api/v1/health", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"status":"ok","version":"vtest"}`))
		})
		_ = http.ListenAndServe(os.Getenv("MILEPOST_LISTEN"), mux)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestSmokeReturnsVersion(t *testing.T) {
	t.Setenv("MILEPOST_SMOKE_HELPER", "1")
	v, err := Smoke(t.Context(), os.Args[0])
	if err != nil || v != "vtest" {
		t.Fatalf("Smoke = %q, %v", v, err)
	}
}

func TestLoopMarksStaleStatusFailed(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2")
	if err := WriteStatus(cfg.StateDir, Status{State: StateChecking, SHA: "abc"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	Loop(ctx, u, time.Millisecond)
	st := ReadStatus(cfg.StateDir)
	if st.State != StateFailed || !strings.Contains(st.Message, "interrupted") {
		t.Errorf("status = %+v", st)
	}
}

func TestLoopRunsRequestOnce(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2")
	if err := WriteRequest(cfg.StateDir, Request{SHA: target}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	Loop(ctx, u, 10*time.Millisecond)
	if _, ok := ReadRequest(cfg.StateDir); ok {
		t.Error("the request was not consumed")
	}
	if n := countCalls(f, "launchctl bootstrap"); n != 1 {
		t.Errorf("the server was started %d times, want 1", n)
	}
	if st := ReadStatus(cfg.StateDir); st.State != StateSucceeded {
		t.Errorf("status = %+v", st)
	}
}

// systemd starts the updater for each request, so a file that stays would make
// it start again and again.
func TestOnceRemovesWhatIsNoRequest(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2")
	if err := os.MkdirAll(cfg.StateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(requestPath(cfg.StateDir), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	Once(t.Context(), u)
	if _, err := os.Stat(requestPath(cfg.StateDir)); err == nil {
		t.Error("the file is still there")
	}
	if len(f.calls) != 0 || ReadStatus(cfg.StateDir).State != StateIdle {
		t.Errorf("calls = %v", f.calls)
	}
}

// make deploy-vps and make rollback-vps hold the same lock.
func TestOnceDoesNotRunNextToAnotherUpdate(t *testing.T) {
	t.Parallel()
	f := &fakeRunner{}
	u, cfg, _ := newUpdater(t, f, "v2")
	unlock, err := lock(cfg.LockPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteRequest(cfg.StateDir, Request{SHA: target}); err != nil {
		t.Fatal(err)
	}
	Once(t.Context(), u)
	if st := ReadStatus(cfg.StateDir); st.State != StateFailed || st.SHA != target || !strings.Contains(st.Message, "make deploy-vps") {
		t.Errorf("status = %+v", st)
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %v", f.calls)
	}
	// Nothing to repair before the next try.
	unlock()
	if err := WriteRequest(cfg.StateDir, Request{SHA: target}); err != nil {
		t.Fatal(err)
	}
	Once(t.Context(), u)
	if st := ReadStatus(cfg.StateDir); st.State != StateSucceeded {
		t.Errorf("status = %+v", st)
	}
}

func countCalls(f *fakeRunner, sub string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.Contains(c, sub) {
			n++
		}
	}
	return n
}
