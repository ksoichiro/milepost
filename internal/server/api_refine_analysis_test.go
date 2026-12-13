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

// analyzeRunner answers Analyze with fixed suggestions, or waits for release.
type analyzeRunner struct {
	*gateRunner
	sugg []refine.Suggestion
}

func (a *analyzeRunner) Analyze(ctx context.Context, _ refine.AnalyzeInput) ([]refine.Suggestion, error) {
	select {
	case <-a.release:
		return a.sugg, nil
	case <-ctx.Done():
		return nil, &refine.Error{Kind: model.RefineErrorOther, Reason: "cancelled"}
	}
}

// newAnalysisServer wires a real manager over an analyzeRunner and seeds one
// applied refinement with a blank in project AN.
func newAnalysisServer(t *testing.T) (*httptest.Server, *store.Store, *analyzeRunner) {
	t.Helper()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	off := false
	if _, err := st.CreateProject(ctx, "t", model.CreateProjectInput{Prefix: "AN", Name: "An", RefineAutoApply: &off}); err != nil {
		t.Fatal(err)
	}
	body := "b"
	if _, err := st.CreateTask(ctx, "t", "AN", model.CreateTaskInput{Title: "idea", Body: &body}); err != nil {
		t.Fatal(err)
	}
	id := model.DisplayID{Prefix: "AN", Number: 1}
	_, rc, err := st.StartRefinement(ctx, "t", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SucceedRefinement(ctx, rc.RefinementID, "T", "**[TBD: which port]**", nil, "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ApplyRefinement(ctx, "t", id, rc.RefinementID); err != nil {
		t.Fatal(err)
	}
	r := &analyzeRunner{gateRunner: newGateRunner(), sugg: []refine.Suggestion{{Text: "Do not ask about ports.", Rationale: "twice"}}}
	m := refine.NewManager(st, r, refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 2, Language: "English"}, "")
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Refine: m}))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)
	return ts, st, r
}

func TestRefineAnalysisEndpoints(t *testing.T) {
	t.Parallel()
	ts, _, r := newAnalysisServer(t)
	url := ts.URL + "/api/v1/projects/an/refine-analyses"

	code, b := doJSON(t, http.MethodPost, url, `{"period_days":14,"max_runs":50}`)
	if code != http.StatusCreated {
		t.Fatalf("start = %d %s", code, b)
	}
	var a model.RefineAnalysis
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatal(err)
	}
	if a.State != "running" || a.Trigger != "manual" || a.PeriodDays != 14 || a.MaxRuns != 50 || a.Suggestions == nil {
		t.Errorf("started = %+v (%s)", a, b)
	}
	for _, key := range []string{`"id"`, `"state"`, `"trigger"`, `"actor"`, `"backend"`, `"period_days"`, `"max_runs"`, `"refinements"`, `"blanks"`, `"error"`, `"created_at"`, `"finished_at"`, `"suggestions"`} {
		if !strings.Contains(string(b), key) {
			t.Errorf("response lacks %s: %s", key, b)
		}
	}
	// One at a time per project.
	if code, b := doJSON(t, http.MethodPost, url, `{}`); code != http.StatusConflict {
		t.Errorf("second start = %d %s", code, b)
	}
	close(r.release)

	var got []model.RefineAnalysis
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
			t.Fatalf("analysis did not finish: %s", b)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got[0].Refinements != 1 || got[0].Blanks != 1 || len(got[0].Suggestions) != 1 || got[0].Suggestions[0].Status != "pending" {
		t.Fatalf("analysis = %+v", got[0])
	}
	sid := got[0].Suggestions[0].ID

	code, b = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/refine-suggestions/"+sid, `{"status":"approved","text":"Never ask about ports."}`)
	var x model.RefineSuggestion
	if code != http.StatusOK || json.Unmarshal(b, &x) != nil || x.Status != "approved" || x.Text != "Never ask about ports." || x.DecidedAt == nil {
		t.Fatalf("approve = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/refine-suggestions/"+sid, `{"status":"maybe"}`); code != http.StatusUnprocessableEntity {
		t.Errorf("bad status = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/refine-suggestions/"+sid, `{"text":"  "}`); code != http.StatusUnprocessableEntity {
		t.Errorf("empty text = %d %s", code, b)
	}
	if code, _ := doJSON(t, http.MethodPatch, ts.URL+"/api/v1/refine-suggestions/nope", `{"status":"rejected"}`); code != http.StatusNotFound {
		t.Errorf("unknown suggestion = %d", code)
	}
}

func TestRefineAnalysisValidation(t *testing.T) {
	t.Parallel()
	ts, _, _ := newAnalysisServer(t)
	url := ts.URL + "/api/v1/projects/AN/refine-analyses"
	for _, body := range []string{`{"period_days":0}`, `{"period_days":91}`, `{"max_runs":0}`, `{"max_runs":501}`} {
		if code, b := doJSON(t, http.MethodPost, url, body); code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s", body, code, b)
		}
	}
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/NOPE/refine-analyses", `{}`); code != http.StatusNotFound {
		t.Errorf("unknown project = %d", code)
	}
	if code, _ := doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/NOPE/refine-analyses", ""); code != http.StatusNotFound {
		t.Errorf("list unknown project = %d", code)
	}
	if code, b := doJSON(t, http.MethodPost, url, `{"period_days":90,"max_runs":500}`); code != http.StatusCreated {
		t.Errorf("upper limits = %d %s", code, b)
	}
}

func TestRefineAnalysisWithoutManager(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/MOD/refine-analyses", `{}`); code != http.StatusServiceUnavailable {
		t.Errorf("start without refine = %d, want 503", code)
	}
	if code, b := doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/MOD/refine-analyses", ""); code != http.StatusOK || strings.TrimSpace(string(b)) != "[]" {
		t.Errorf("list = %d %s", code, b)
	}
}

func TestProjectCarriesRefineAnalysisEnabled(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	code, b := doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/MOD", "")
	if code != http.StatusOK || !strings.Contains(string(b), `"refine_analysis_enabled":true`) {
		t.Fatalf("get = %d %s", code, b)
	}
	code, b = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/projects/MOD", `{"refine_analysis_enabled":false}`)
	if code != http.StatusOK || !strings.Contains(string(b), `"refine_analysis_enabled":false`) {
		t.Errorf("patch = %d %s", code, b)
	}
}

func TestProjectCarriesRefineReviewToTodo(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	code, b := doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/MOD", "")
	if code != http.StatusOK || !strings.Contains(string(b), `"refine_review_to_todo":true`) {
		t.Fatalf("get = %d %s", code, b)
	}
	code, b = doJSON(t, http.MethodPatch, ts.URL+"/api/v1/projects/MOD", `{"refine_review_to_todo":false}`)
	if code != http.StatusOK || !strings.Contains(string(b), `"refine_review_to_todo":false`) {
		t.Errorf("patch = %d %s", code, b)
	}
}
