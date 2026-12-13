package cli

import (
	"path/filepath"
	"testing"

	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func TestHostServerURL(t *testing.T) {
	for _, tc := range []struct{ listen, base, want string }{
		{"127.0.0.1:3832", "/", "http://127.0.0.1:3832"},
		{"0.0.0.0:3832", "/", "http://127.0.0.1:3832"},
		{":3832", "/", "http://127.0.0.1:3832"},
		{"127.0.0.1:4000", "/pv/x/", "http://127.0.0.1:4000/pv/x"},
	} {
		got := hostServerURL(config.Config{Listen: tc.listen, BasePath: tc.base})
		if got != tc.want {
			t.Errorf("hostServerURL(%q, %q) = %q, want %q", tc.listen, tc.base, got, tc.want)
		}
	}
}

func TestHostServerURLOverride(t *testing.T) {
	cfg := config.Config{Listen: "127.0.0.1:4000", BasePath: "/pv/x/"}
	cfg.Agent.HostURL = "http://127.0.0.1:3833/pv/x/"
	if got, want := hostServerURL(cfg), "http://127.0.0.1:3833/pv/x"; got != want {
		t.Errorf("hostServerURL = %q, want %q", got, want)
	}
}

func TestFailInterruptedAgentJobs(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if _, err := st.CreateProject(ctx, "tester", model.CreateProjectInput{Prefix: "MOD", Name: "Module"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "one"}); err != nil {
		t.Fatal(err)
	}
	id := model.DisplayID{Prefix: "MOD", Number: 1}
	done, err := st.CreateAgentJob(ctx, "tester", id, model.AgentJobFinish, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CompleteAgentJob(ctx, done.ID, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	running, err := st.CreateAgentJob(ctx, "tester", id, model.AgentJobFinish, nil, "")
	if err != nil {
		t.Fatal(err)
	}

	failInterruptedAgentJobs(ctx, st)

	got, err := st.GetAgentJob(ctx, running.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != model.AgentJobFailed || got.Error != "interrupted by a server restart" {
		t.Errorf("running job = %+v", got)
	}
	// A job that already ended keeps its outcome.
	if got, err := st.GetAgentJob(ctx, done.ID); err != nil || got.State != model.AgentJobSucceeded {
		t.Errorf("finished job = %+v, err %v", got, err)
	}
}
