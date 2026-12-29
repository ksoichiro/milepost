package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/binaries"
	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store/storetest"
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
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "fuda.db"))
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

// TestHostSetNeedsASessionToken: without it the host would talk to the server
// with whatever this machine is configured with.
func TestHostSetNeedsASessionToken(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir(), Token: "of this machine"}
	hosts, err := newHostSet(cfg, binaries.New(nil, nil), "https://milepost.example")
	if err != nil {
		t.Fatal(err)
	}
	err = hosts.Launch(t.Context(), agent.SessionLaunch{SessionID: "01J00000000000000000000000"})
	if err == nil || !strings.Contains(err.Error(), "no session token") {
		t.Fatalf("err = %v", err)
	}
	if hosts.Files == filepath.Join(cfg.DataDir, "agents") {
		t.Fatal("the hosts share the files of a server on this machine")
	}
	if live, err := hosts.Live(); err != nil || len(live) != 0 {
		t.Fatalf("live = %v", live)
	}
}

func TestRemoteExecutorMakesRepositories(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	for _, k := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+k+"_NAME", "t")
		t.Setenv("GIT_"+k+"_EMAIL", "t@example.com")
	}
	var cfg config.Config
	cfg.Repos.Dir = filepath.Join(t.TempDir(), "repos")
	cfg.GitHub.GhPath = "/none/gh"
	e := newRemoteExecutor(cfg, nil, func(string) (string, error) { return "", os.ErrNotExist })
	dir, err := e.CreateRepo(t.Context(), agent.RepoCreate{Prefix: "RUN", Name: "Runners", Owner: "job"})
	if err != nil || dir != filepath.Join(cfg.Repos.Dir, "run") {
		t.Fatalf("made %q, %v", dir, err)
	}
	if _, err := e.GitHub().View(t.Context(), "pr"); err == nil {
		t.Fatal("a missing gh answered")
	}
	cfg.Agent.Stub = true
	if _, ok := newRemoteExecutor(cfg, nil, nil).GitHub().(agent.StubGitHub); !ok {
		t.Fatal("a stub runner uses the real gh")
	}
}
