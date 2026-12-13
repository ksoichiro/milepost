package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// relateRunner answers Relate with fixed candidates once released.
type relateRunner struct {
	*gateRunner
	found []refine.RelatedCandidate
}

func (r *relateRunner) Relate(ctx context.Context, _ refine.RelateInput) ([]refine.RelatedCandidate, error) {
	select {
	case <-r.release:
		return r.found, nil
	case <-ctx.Done():
		return nil, &refine.Error{Kind: model.RefineErrorOther, Reason: "cancelled"}
	}
}

func newRelationServer(t *testing.T) (*httptest.Server, *store.Store, *relateRunner) {
	t.Helper()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, "t", model.CreateProjectInput{Prefix: "RS", Name: "Rs"}); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"export csv", "csv export", "unrelated"} {
		if _, err := st.CreateTask(ctx, "t", "RS", model.CreateTaskInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	r := &relateRunner{gateRunner: newGateRunner(), found: []refine.RelatedCandidate{{ID: "RS-2", Kind: "duplicates", Reason: "same work"}}}
	m := refine.NewManager(st, r, refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 2, Language: "English"}, "")
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Refine: m}))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)
	return ts, st, r
}

func TestRelationScanEndpoints(t *testing.T) {
	t.Parallel()
	ts, _, r := newRelationServer(t)
	url := ts.URL + "/api/v1/tasks/RS-1/relation-scans"

	if code, b := doJSON(t, http.MethodGet, url, ""); code != http.StatusOK || strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("list before = %d %s", code, b)
	}
	code, b := doJSON(t, http.MethodPost, url, "")
	if code != http.StatusCreated {
		t.Fatalf("start = %d %s", code, b)
	}
	var sc model.RelationScan
	if err := json.Unmarshal(b, &sc); err != nil {
		t.Fatal(err)
	}
	if sc.State != "running" || sc.Candidates == nil {
		t.Errorf("started = %+v (%s)", sc, b)
	}
	for _, key := range []string{`"id"`, `"task_id"`, `"state"`, `"actor"`, `"backend"`, `"compared"`, `"error"`, `"created_at"`, `"finished_at"`, `"candidates"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("response lacks %s: %s", key, b)
		}
	}
	// One at a time per task.
	if code, b := doJSON(t, http.MethodPost, url, ""); code != http.StatusConflict {
		t.Errorf("second start = %d %s", code, b)
	}
	close(r.release)

	var got []model.RelationScan
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, b = doJSON(t, http.MethodGet, url, "")
		if code != http.StatusOK {
			t.Fatalf("list = %d %s", code, b)
		}
		got = nil
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if len(got) == 1 && got[0].State == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan did not finish: %s", b)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got[0].Compared != 2 || len(got[0].Candidates) != 1 {
		t.Fatalf("scan = %+v", got[0])
	}
	c := got[0].Candidates[0]
	if c.DisplayID != "RS-2" || c.Title != "csv export" || c.Kind != "duplicates" || c.Reason != "same work" || c.Status != "pending" {
		t.Fatalf("candidate = %+v", c)
	}

	patch := ts.URL + "/api/v1/relation-candidates/" + c.ID
	code, b = doJSON(t, http.MethodPatch, patch, `{"status":"linked"}`)
	var linked model.RelationCandidate
	if code != http.StatusOK || json.Unmarshal(b, &linked) != nil || linked.Status != "linked" || linked.DecidedAt == nil {
		t.Fatalf("link = %d %s", code, b)
	}
	code, b = doJSON(t, http.MethodGet, ts.URL+"/api/v1/tasks/RS-1", "")
	if code != http.StatusOK || !strings.Contains(string(b), `"kind":"duplicates"`) || !strings.Contains(string(b), `"RS-2"`) {
		t.Errorf("task after link = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPatch, patch, `{"status":"pending"}`); code != http.StatusConflict {
		t.Errorf("reopen linked = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPatch, patch, `{"status":"maybe"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("bad status = %d %s", code, b)
	}
	if code, _ := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/relation-candidates/nope", `{"status":"dismissed"}`); code != http.StatusNotFound {
		t.Errorf("unknown candidate = %d", code)
	}
}

func TestRelationScanErrors(t *testing.T) {
	t.Parallel()
	ts, _, _ := newRelationServer(t)
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks/RS-99/relation-scans", ""); code != http.StatusNotFound {
		t.Errorf("unknown task = %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks/bogus/relation-scans", ""); code != http.StatusUnprocessableEntity {
		t.Errorf("bad id = %d", code)
	}
	if code, _ := doJSON(t, http.MethodGet, ts.URL+"/api/v1/tasks/RS-99/relation-scans", ""); code != http.StatusNotFound {
		t.Errorf("list unknown task = %d", code)
	}
}

func TestRelationScanWithoutManager(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks/MOD-1/relation-scans", ""); code != http.StatusServiceUnavailable {
		t.Errorf("start without refine = %d, want 503", code)
	}
}
