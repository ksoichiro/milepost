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
	if err := WriteStatus(cfg.StateDir, Status{State: StateBuilding, SHA: "abc"}); err != nil {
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
	f := &fakeRunner{newBin: "v2"}
	u, cfg, sha := newUpdater(t, f, "v2")
	if err := WriteRequest(cfg.StateDir, Request{SHA: sha}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	Loop(ctx, u, 10*time.Millisecond)
	if _, ok := ReadRequest(cfg.StateDir); ok {
		t.Error("the request was not consumed")
	}
	if n := countCalls(f, "make install"); n != 1 {
		t.Errorf("build ran %d times, want 1", n)
	}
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
