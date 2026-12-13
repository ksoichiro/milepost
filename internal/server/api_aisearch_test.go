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
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// searchRunner translates to a filter that needs the judge and picks AS-1
// once released.
type searchRunner struct{ *gateRunner }

func (r *searchRunner) Translate(context.Context, refine.TranslateInput) (*refine.Translation, error) {
	return &refine.Translation{Query: "open:true", Remainder: "small"}, nil
}

func (r *searchRunner) Judge(ctx context.Context, _ refine.JudgeInput) ([]refine.JudgeMatch, error) {
	select {
	case <-r.release:
		return []refine.JudgeMatch{{ID: "AS-1", Reason: "small enough"}}, nil
	case <-ctx.Done():
		return nil, &refine.Error{Kind: model.RefineErrorOther, Reason: "cancelled"}
	}
}

func newAISearchServer(t *testing.T) (*httptest.Server, *searchRunner) {
	t.Helper()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if _, err := st.CreateProject(ctx, "t", model.CreateProjectInput{Prefix: "AS", Name: "As"}); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"fix typo", "rewrite the server"} {
		if _, err := st.CreateTask(ctx, "t", "AS", model.CreateTaskInput{Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	r := &searchRunner{gateRunner: newGateRunner()}
	m := refine.NewManager(st, r, refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 2, Language: "English"}, "")
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Refine: m}))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)
	return ts, r
}

func TestAISearchEndpoints(t *testing.T) {
	t.Parallel()
	ts, r := newAISearchServer(t)
	url := ts.URL + "/api/v1/projects/AS/ai-searches"

	code, b := doJSON(t, http.MethodPost, url, `{"text":"small tasks"}`)
	if code != http.StatusCreated {
		t.Fatalf("start = %d %s", code, b)
	}
	var a model.AISearch
	if err := json.Unmarshal(b, &a); err != nil {
		t.Fatal(err)
	}
	if a.State != "running" || a.Project != "AS" || a.Matches == nil {
		t.Errorf("started = %+v (%s)", a, b)
	}
	close(r.release)
	deadline := time.Now().Add(5 * time.Second)
	for a.State == "running" {
		if time.Now().After(deadline) {
			t.Fatal("search did not finish")
		}
		time.Sleep(10 * time.Millisecond)
		code, b = doJSON(t, http.MethodGet, ts.URL+"/api/v1/ai-searches/"+a.ID, "")
		if code != http.StatusOK {
			t.Fatalf("get = %d %s", code, b)
		}
		if err := json.Unmarshal(b, &a); err != nil {
			t.Fatal(err)
		}
	}
	if a.State != "succeeded" || !a.Judged || a.Query != "open:true" || len(a.Matches) != 1 || a.Matches[0].DisplayID != "AS-1" || a.Matches[0].Reason != "small enough" {
		t.Errorf("finished = %+v", a)
	}

	code, b = doJSON(t, http.MethodGet, url+"?limit=10", "")
	if code != http.StatusOK || !strings.Contains(string(b), a.ID) {
		t.Errorf("list = %d %s", code, b)
	}

	code, b = doJSON(t, http.MethodPost, ts.URL+"/api/v1/saved-filters",
		`{"name":"Small","query":"open:true","text":"small tasks","judge":true,"search_id":"`+a.ID+`"}`)
	if code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("save = %d %s", code, b)
	}
	var f model.SavedFilter
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if f.Text != "small tasks" || !f.Judge {
		t.Errorf("saved = %+v", f)
	}
	if _, b = doJSON(t, http.MethodGet, ts.URL+"/api/v1/ai-searches/"+a.ID, ""); !strings.Contains(string(b), `"saved":true`) {
		t.Errorf("search not marked saved: %s", b)
	}
}

func TestAISearchErrors(t *testing.T) {
	t.Parallel()
	ts, _ := newAISearchServer(t)
	url := ts.URL + "/api/v1/projects/AS/ai-searches"
	for _, body := range []string{`{"text":""}`, `{"text":"   "}`, `{"text":"` + strings.Repeat("x", 1001) + `"}`} {
		if code, b := doJSON(t, http.MethodPost, url, body); code != http.StatusUnprocessableEntity {
			t.Errorf("%.20s = %d %s", body, code, b)
		}
	}
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/ZZ/ai-searches", `{"text":"x"}`); code != http.StatusNotFound {
		t.Errorf("unknown project = %d", code)
	}
	if code, _ := doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/ZZ/ai-searches", ""); code != http.StatusNotFound {
		t.Errorf("list unknown project = %d", code)
	}
	if code, _ := doJSON(t, http.MethodGet, ts.URL+"/api/v1/ai-searches/nope", ""); code != http.StatusNotFound {
		t.Errorf("unknown search = %d", code)
	}
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/v1/saved-filters", `{"name":"X","text":"x","judge":true,"search_id":"nope"}`); code != http.StatusNotFound {
		t.Errorf("save unknown search = %d", code)
	}
}

func TestAISearchWithoutManager(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	if code, _ := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/MOD/ai-searches", `{"text":"x"}`); code != http.StatusServiceUnavailable {
		t.Errorf("start without refine = %d, want 503", code)
	}
}

func TestAISearchStatsEndpoint(t *testing.T) {
	t.Parallel()
	ts, r := newAISearchServer(t)
	close(r.release)
	code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/projects/AS/ai-searches", `{"text":"small tasks"}`)
	if code != http.StatusCreated {
		t.Fatalf("start = %d %s", code, b)
	}
	var st model.AISearchStats
	deadline := time.Now().Add(5 * time.Second)
	for st.Succeeded == 0 {
		if time.Now().After(deadline) {
			t.Fatal("search did not finish")
		}
		time.Sleep(10 * time.Millisecond)
		code, b = doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/AS/ai-search-stats?days=7&limit=10", "")
		if code != http.StatusOK {
			t.Fatalf("stats = %d %s", code, b)
		}
		if err := json.Unmarshal(b, &st); err != nil {
			t.Fatal(err)
		}
	}
	if st.Searches != 1 || st.Judged != 1 || len(st.Conditions) != 1 || st.Conditions[0].Text != "small tasks" ||
		len(st.JudgedSearches) != 1 || len(st.JudgedSearches[0].Matches) != 1 || st.JudgedSearches[0].Matches[0].Reason != "small enough" {
		t.Errorf("stats = %s", b)
	}
	for _, q := range []string{"?days=366", "?limit=1001", "?days=-1"} {
		if code, b := doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/AS/ai-search-stats"+q, ""); code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s", q, code, b)
		}
	}
	if code, _ := doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/ZZ/ai-search-stats", ""); code != http.StatusNotFound {
		t.Errorf("unknown project = %d", code)
	}
}
