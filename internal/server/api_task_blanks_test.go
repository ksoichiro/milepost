package server_test

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/refine"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// checkRunner rewrites every label to a fixed text and records what it saw.
type checkRunner struct {
	*gateRunner
	mu     sync.Mutex
	inputs []refine.CheckInput
}

func (r *checkRunner) CheckBlanks(_ context.Context, in refine.CheckInput) (map[int]string, error) {
	r.mu.Lock()
	r.inputs = append(r.inputs, in)
	r.mu.Unlock()
	out := map[int]string{}
	for i := range in.Labels {
		out[i+1] = "rewritten label"
	}
	return out, nil
}

func (r *checkRunner) calls() []refine.CheckInput {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]refine.CheckInput(nil), r.inputs...)
}

func newCheckServer(t *testing.T) (url string, r *checkRunner) {
	t.Helper()
	st, err := storetest.Open(context.Background(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	r = &checkRunner{gateRunner: newGateRunner()}
	m := refine.NewManager(st, r, refine.Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 1, Language: "Japanese"}, "")
	ts := httptest.NewServer(server.New(st, server.Options{Version: "test", Refine: m}))
	t.Cleanup(ts.Close)
	t.Cleanup(m.Close)
	return ts.URL, r
}

const blankText = "## 概要\n\n**[TBD: どちらにするか]**\n"

func TestAgentTaskBlankLabelsAreRewritten(t *testing.T) {
	url, r := newCheckServer(t)
	ctx := context.Background()
	agent := client.New(url, "claude-code", "").WithHTTPClient(testHTTPClient(t))
	if _, err := agent.CreateProject(ctx, model.CreateProjectInput{Prefix: "BL", Name: "Blanks"}); err != nil {
		t.Fatal(err)
	}
	body := blankText
	task, err := agent.CreateTask(ctx, "BL", model.CreateTaskInput{Title: "t", Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	want := "## 概要\n\n**[TBD: rewritten label]**\n"
	if task.Body == nil || *task.Body != want {
		t.Fatalf("created body = %v, want %q", task.Body, want)
	}
	if got := r.calls(); len(got) != 1 || got[0].Title != "t" || got[0].Language != "Japanese" {
		t.Fatalf("check inputs = %+v", got)
	}

	// An update with a new body is checked too, with the stored title.
	next := "x\n\n**[TBD: どれにするか]**\n"
	upd, err := agent.UpdateTask(ctx, task.DisplayID, model.UpdateTaskInput{Body: &next})
	if err != nil {
		t.Fatal(err)
	}
	if upd.Body == nil || *upd.Body != "x\n\n**[TBD: rewritten label]**\n" {
		t.Fatalf("updated body = %v", upd.Body)
	}
	if got := r.calls(); len(got) != 2 || got[1].Title != "t" {
		t.Fatalf("check inputs = %+v", got)
	}
}

func TestOwnerTaskBlankLabelsAreKept(t *testing.T) {
	url, r := newCheckServer(t)
	ctx := context.Background()
	owner := client.New(url, "ksoichiro", "").WithHTTPClient(testHTTPClient(t))
	if _, err := owner.CreateProject(ctx, model.CreateProjectInput{Prefix: "BO", Name: "Owner"}); err != nil {
		t.Fatal(err)
	}
	body := blankText
	task, err := owner.CreateTask(ctx, "BO", model.CreateTaskInput{Title: "t", Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	if task.Body == nil || *task.Body != blankText {
		t.Fatalf("body = %v, want it untouched", task.Body)
	}
	if got := r.calls(); len(got) != 0 {
		t.Fatalf("check ran for the owner: %+v", got)
	}
}
