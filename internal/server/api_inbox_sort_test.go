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

// sortRunner answers Sort with a stay once released.
type sortRunner struct {
	*gateRunner
}

func (r *sortRunner) SortRead(context.Context, refine.SortReadInput) (refine.SortReadOutput, error) {
	return refine.SortReadOutput{}, nil
}

func (r *sortRunner) Sort(ctx context.Context, _ refine.SortStepInput) (refine.SortOutput, error) {
	select {
	case <-r.release:
		return refine.SortOutput{Decision: model.SortStay, Candidates: []model.SortCandidate{{Project: "AAA", Reason: "maybe"}},
			Reason: "unclear", Title: "Rewritten", Body: "Body"}, nil
	case <-ctx.Done():
		return refine.SortOutput{}, &refine.Error{Kind: model.RefineErrorOther, Reason: "cancelled"}
	}
}

func TestInboxSortEndpoints(t *testing.T) {
	t.Parallel()
	captureLogs(t)
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	for _, p := range []string{"IN", "AAA"} {
		if _, err := st.CreateProject(ctx, "t", model.CreateProjectInput{Prefix: p, Name: p}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.CreateTask(ctx, "t", p, model.CreateTaskInput{Title: "task of " + p}); err != nil {
			t.Fatal(err)
		}
	}
	on := true
	if _, err := st.UpdateProject(ctx, "t", "IN", model.UpdateProjectInput{Inbox: &on}); err != nil {
		t.Fatal(err)
	}
	r := &sortRunner{gateRunner: newGateRunner()}
	m := refine.NewManager(st, r, refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 2, Language: "English"}, "")
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Refine: m}))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)

	url := ts.URL + "/api/v1/tasks/IN-1/inbox-sorts"
	if code, b := doJSON(t, http.MethodGet, url, ""); code != http.StatusOK || strings.TrimSpace(string(b)) != "[]" {
		t.Fatalf("list before = %d %s", code, b)
	}
	if code, b := doJSON(t, http.MethodPost, ts.URL+"/api/v1/tasks/AAA-1/inbox-sorts", ""); code != http.StatusUnprocessableEntity {
		t.Errorf("sort outside the inbox = %d %s", code, b)
	}
	code, b := doJSON(t, http.MethodPost, url, "")
	if code != http.StatusCreated {
		t.Fatalf("start = %d %s", code, b)
	}
	var x model.InboxSort
	if err := json.Unmarshal(b, &x); err != nil || x.State != "running" || x.Candidates == nil {
		t.Fatalf("started = %+v (%s) %v", x, b, err)
	}
	if code, b := doJSON(t, http.MethodPost, url, ""); code != http.StatusConflict {
		t.Errorf("second start = %d %s", code, b)
	}
	close(r.release)

	deadline := time.Now().Add(5 * time.Second)
	var list []model.InboxSort
	for {
		code, b = doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/IN/inbox-sorts", "")
		if code != http.StatusOK {
			t.Fatalf("project list = %d %s", code, b)
		}
		list = nil
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatal(err)
		}
		if len(list) == 1 && list[0].State == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sort did not finish: %s", b)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := list[0]; got.Outcome != "stayed" || len(got.Candidates) != 1 || got.Candidates[0].Project != "AAA" || !got.Rewritten {
		t.Fatalf("sort = %+v", got)
	}
	if code, b := doJSON(t, http.MethodGet, ts.URL+"/api/v1/projects/NOPE/inbox-sorts", ""); code != http.StatusNotFound {
		t.Errorf("unknown project = %d %s", code, b)
	}
}
