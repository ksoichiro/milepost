package cli

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/config"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/server"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// The hooks of an agent on a runner have a session token only, and the checkout
// is at the runner's path, not at the server's.
func TestHooksWorkUnderASessionToken(t *testing.T) {
	ctx := t.Context()
	st, err := storetest.Open(ctx, filepath.Join(t.TempDir(), "milepost.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	srv := httptest.NewServer(server.New(st, server.Options{Version: "test", Token: "secret"}))
	t.Cleanup(srv.Close)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	en, err := st.AddRunner(ctx, "studio")
	must(err)
	reg, err := st.RegisterRunner(ctx, en.Code)
	must(err)
	repo, serverRepo := gitInit(t), gitInit(t)
	gitRun(t, repo, "commit", "--allow-empty", "-m", "fix MOD-42")
	_, err = st.CreateProject(ctx, "owner", model.CreateProjectInput{Prefix: "MOD", Name: "Module", RepoPath: &serverRepo})
	must(err)
	_, err = st.SetProjectRunners(ctx, "owner", "MOD", []model.ProjectRunnerInput{{Runner: "studio", RepoPath: repo}})
	must(err)
	task, err := st.CreateTask(ctx, "owner", "MOD", model.CreateTaskInput{Title: "work"})
	must(err)
	id, err := model.ParseDisplayID(task.DisplayID)
	must(err)
	a, err := st.CreateAgentSession(ctx, "owner", id, model.NewAgentSession{ConversationID: "c", PermissionMode: "auto"})
	must(err)
	token, err := st.IssueSessionToken(ctx, a.ID, reg.RunnerID)
	must(err)
	tokenFile := filepath.Join(t.TempDir(), "session-token")
	must(os.WriteFile(tokenFile, []byte(token+"\n"), 0o600))
	t.Setenv("MILEPOST_AGENT_ID", a.ID)

	if d, r := runGuardWithToken(t, srv, repo, "git push", tokenFile); d != "deny" || !strings.Contains(r, "MOD-42") {
		t.Errorf("guard: decision = %q (%s)", d, r)
	}
	// The guard's call left the environment of an agent on a runner in place.
	cmd := NewRootCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"--url", srv.URL, "agent", "context", "--dir", repo})
	if err := execute(cmd); err != nil || !strings.Contains(out.String(), "project MOD (Module)") {
		t.Errorf("context = %q, %v (stderr %q)", out.String(), err, errOut.String())
	}
}

func TestMatchProjectByRunnerPath(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	root := resolvePath(t.TempDir())
	elsewhere := "/srv/none"
	ps := []model.Project{
		{Prefix: "SRV", RepoPath: &root},
		{Prefix: "OTH", RepoPath: &elsewhere, RunnerPaths: []model.RunnerPath{{Runner: "laptop", RepoPath: root}}},
		{Prefix: "OWN", RunnerPaths: []model.RunnerPath{{Runner: "studio", RepoPath: root}}},
	}
	match := func(ps []model.Project) string {
		if p := matchProject(ps, root); p != nil {
			return p.Prefix
		}
		return ""
	}
	if got := match(ps); got != "SRV" {
		t.Errorf("a machine that is no runner matched %q, want the server's path", got)
	}
	if got := match(ps[1:]); got != "OTH" {
		t.Errorf("without a server path: %q, want any runner's path", got)
	}
	if err := config.SaveRunner(config.Runner{URL: "https://example.test", Name: "studio", Token: "x", MaxAI: 1, MaxOps: 1}); err != nil {
		t.Fatal(err)
	}
	if got := match(ps); got != "OWN" {
		t.Errorf("on runner studio: %q, want its own path", got)
	}
}
