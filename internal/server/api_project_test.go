package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os/exec"
	"testing"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/server"
)

func apiStatus(t *testing.T, err error) int {
	t.Helper()
	var ae *client.APIError
	if !errors.As(err, &ae) {
		t.Fatalf("not an APIError: %v", err)
	}
	return ae.Status
}

func TestCreateAndGetProject(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	p, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Prefix != "MOD" {
		t.Errorf("prefix = %q", p.Prefix)
	}
	got, err := c.GetProject(ctx, "mod")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != p.ID {
		t.Errorf("id mismatch")
	}
	list, err := c.ListProjects(ctx, false)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	name := "Renamed"
	up, err := c.UpdateProject(ctx, "MOD", model.UpdateProjectInput{Name: &name})
	if err != nil || up.Name != name {
		t.Fatalf("update = %+v, %v", up, err)
	}
}

func TestCreateProjectInvalidPrefixIs422(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	_, err := c.CreateProject(context.Background(), model.CreateProjectInput{Prefix: "bad", Name: "x"})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Errorf("status = %d", got)
	}
}

func TestUnknownProjectIs404(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	_, err := c.GetProject(context.Background(), "NOPE")
	if got := apiStatus(t, err); got != http.StatusNotFound {
		t.Errorf("status = %d", got)
	}
}

func TestDuplicateProjectIs409(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	in := model.CreateProjectInput{Prefix: "DUP", Name: "x"}
	if _, err := c.CreateProject(ctx, in); err != nil {
		t.Fatal(err)
	}
	_, err := c.CreateProject(ctx, in)
	if got := apiStatus(t, err); got != http.StatusConflict {
		t.Errorf("status = %d", got)
	}
}

func TestTaskTypeLifecycle(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	base, err := c.ListTaskTypes(ctx, "MOD")
	if err != nil {
		t.Fatal(err)
	}
	ty, err := c.CreateTaskType(ctx, "MOD", model.CreateTypeInput{Name: "chore"})
	if err != nil {
		t.Fatal(err)
	}
	n := "chores"
	ty, err = c.UpdateTaskType(ctx, ty.ID, model.UpdateTypeInput{Name: &n})
	if err != nil || ty.Name != n {
		t.Fatalf("update = %+v, %v", ty, err)
	}
	if err := c.DeleteTaskType(ctx, ty.ID, ""); err != nil {
		t.Fatal(err)
	}
	after, _ := c.ListTaskTypes(ctx, "MOD")
	if len(after) != len(base) {
		t.Errorf("len = %d, want %d", len(after), len(base))
	}
}

func TestStatusLifecycle(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	st, err := c.CreateStatus(ctx, "MOD", model.CreateStatusInput{Name: "review", Category: model.CategoryInProgress})
	if err != nil {
		t.Fatal(err)
	}
	n := "qa"
	st, err = c.UpdateStatus(ctx, st.ID, model.UpdateStatusInput{Name: &n})
	if err != nil || st.Name != n {
		t.Fatalf("update = %+v, %v", st, err)
	}
	if err := c.DeleteStatus(ctx, st.ID, ""); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteStatusInUseIs409(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	sts, err := c.ListStatuses(ctx, "MOD")
	if err != nil || len(sts) == 0 {
		t.Fatalf("statuses = %v, %v", sts, err)
	}
	// The default status is protected from deletion regardless of use.
	var def *model.Status
	for i := range sts {
		if sts[i].IsDefault {
			def = &sts[i]
		}
	}
	if def == nil {
		t.Fatal("no default status")
	}
	err = c.DeleteStatus(ctx, def.ID, "")
	if got := apiStatus(t, err); got != http.StatusConflict {
		t.Errorf("status = %d", got)
	}
}

func TestMoveStatusEndpoint(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	sts, err := c.ListStatuses(ctx, "MOD")
	if err != nil || len(sts) < 2 {
		t.Fatalf("statuses = %v, %v", sts, err)
	}
	last := sts[len(sts)-1]
	top := "top"
	mv, err := c.MoveStatus(ctx, last.ID, model.MoveInput{Position: &top})
	if err != nil || mv.ID != last.ID || mv.Rank >= sts[0].Rank {
		t.Fatalf("move = %+v, %v", mv, err)
	}
	got, err := c.ListStatuses(ctx, "MOD")
	if err != nil || got[0].ID != last.ID {
		t.Fatalf("list = %+v, %v", got, err)
	}
}

func TestMoveTaskTypeEndpointUnknownIDIs404(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	top := "top"
	_, err := c.MoveTaskType(context.Background(), "nope", model.MoveInput{Position: &top})
	if got := apiStatus(t, err); got != http.StatusNotFound {
		t.Errorf("status = %d", got)
	}
}

func TestMoveStatusTwoAnchorsIs422(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"}); err != nil {
		t.Fatal(err)
	}
	sts, err := c.ListStatuses(ctx, "MOD")
	if err != nil || len(sts) < 3 {
		t.Fatalf("statuses = %v, %v", sts, err)
	}
	_, err = c.MoveStatus(ctx, sts[0].ID, model.MoveInput{After: &sts[1].ID, Before: &sts[2].ID})
	if got := apiStatus(t, err); got != http.StatusUnprocessableEntity {
		t.Errorf("status = %d", got)
	}
}

func TestListProjectsIncludesOpenTaskCount(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	setupProject(t, c)
	mkTask(t, c, "open")
	mkTask(t, c, "done", func(in *model.CreateTaskInput) { in.Status = sp("Done") })
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/v1/projects")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got []model.ProjectSummary
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Prefix != "MOD" || got[0].OpenTaskCount != 1 {
		t.Fatalf("projects = %+v", got)
	}
}

func TestProjectRepoPathOverHTTP(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	dir := t.TempDir()
	repo, lang := dir, "English"
	p, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "RPH", Name: "Repo", RepoPath: &repo, RefineLanguage: &lang})
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath == nil || *p.RepoPath != dir || p.RefineLanguage == nil || *p.RefineLanguage != "English" {
		t.Fatalf("create = repo %v, lang %v", p.RepoPath, p.RefineLanguage)
	}

	empty := ""
	up, err := c.UpdateProject(ctx, "RPH", model.UpdateProjectInput{RepoPath: &empty, RefineLanguage: &empty})
	if err != nil {
		t.Fatal(err)
	}
	if up.RepoPath != nil || up.RefineLanguage != nil {
		t.Errorf("empty string should clear: repo %v, lang %v", up.RepoPath, up.RefineLanguage)
	}

	rel := "relative/path"
	if _, err := c.UpdateProject(ctx, "RPH", model.UpdateProjectInput{RepoPath: &rel}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("relative update: err = %v, want 422", err)
	}
	_, err = c.CreateProject(ctx, model.CreateProjectInput{Prefix: "RPI", Name: "Rel", RepoPath: &rel})
	if apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("relative create: err = %v, want 422", err)
	}
}

func TestProjectAgentLocalFilesOverHTTP(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	p, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "MOD", Name: "Mod"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.AgentLocalFiles) != 2 {
		t.Fatalf("default = %v", p.AgentLocalFiles)
	}
	q, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "QQQ", Name: "Q", AgentLocalFiles: &[]string{"a.md"}})
	if err != nil || len(q.AgentLocalFiles) != 1 || q.AgentLocalFiles[0] != "a.md" {
		t.Fatalf("create = %+v, %v", q, err)
	}
	up, err := c.UpdateProject(ctx, "MOD", model.UpdateProjectInput{AgentLocalFiles: &[]string{}})
	if err != nil || up.AgentLocalFiles == nil || len(up.AgentLocalFiles) != 0 {
		t.Fatalf("update = %+v, %v", up, err)
	}
	if _, err := c.UpdateProject(ctx, "MOD", model.UpdateProjectInput{AgentLocalFiles: &[]string{"../x"}}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Fatalf("invalid pattern err = %v, want 422", err)
	}
}

func TestListProjectsReturnsRepoURL(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t)
	ctx := context.Background()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "git@github.com:o/r.git"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	other := t.TempDir()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "GHP", Name: "Gh", RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "NOR", Name: "NoRemote", RepoPath: &other}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "NOP", Name: "NoPath"}); err != nil {
		t.Fatal(err)
	}
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/v1/projects")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var got []model.ProjectSummary
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	urls := map[string]string{}
	for _, p := range got {
		urls[p.Prefix] = p.RepoURL
	}
	if urls["GHP"] != "https://github.com/o/r" || urls["NOR"] != "" || urls["NOP"] != "" {
		t.Fatalf("repo urls = %v", urls)
	}
}

// otherOrigin is a runner that reads origins from somewhere else.
type otherOrigin struct{ runner.Local }

func (otherOrigin) OriginURL(_ context.Context, repo string) string {
	return "https://github.com/other" + repo
}

func TestListProjectsAsksTheRepoReader(t *testing.T) {
	t.Parallel()
	ts, c := newTestServer(t, func(o *server.Options) { o.RepoReader = otherOrigin{} })
	dir := t.TempDir()
	if _, err := c.CreateProject(t.Context(), model.CreateProjectInput{Prefix: "GHP", Name: "Gh", RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	resp, err := testHTTPClient(t).Get(ts.URL + "/api/v1/projects")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var ps []model.ProjectSummary
	if err := json.NewDecoder(resp.Body).Decode(&ps); err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 || ps[0].RepoURL != "https://github.com/other"+dir {
		t.Fatalf("projects = %+v", ps)
	}
}

func TestProjectInboxAndMovedOut(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	setupProject(t, c)
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "IN", Name: "Inbox"}); err != nil {
		t.Fatal(err)
	}
	on := true
	p, err := c.UpdateProject(ctx, "in", model.UpdateProjectInput{Inbox: &on})
	if err != nil || !p.Inbox {
		t.Fatalf("set inbox = %+v, %v", p, err)
	}
	ps, err := c.ListProjects(ctx, false)
	if err != nil || len(ps) != 2 || ps[0].Prefix != "IN" || !ps[0].Inbox {
		t.Fatalf("ListProjects = %+v, %v; want the inbox first", ps, err)
	}
	if _, err := c.UpdateProject(ctx, "IN", model.UpdateProjectInput{Archived: &on}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Fatalf("archive the inbox: err = %v, want 422", err)
	}

	if _, err := c.CreateTask(ctx, "IN", model.CreateTaskInput{Title: "loose"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.MoveTaskToProject(ctx, "IN-1", "MOD"); err != nil {
		t.Fatal(err)
	}
	moved, err := c.ListMovedOut(ctx, "in", 7)
	if err != nil || len(moved) != 1 || moved[0].OldDisplayID != "IN-1" || moved[0].Task.DisplayID != "MOD-1" {
		t.Fatalf("ListMovedOut = %+v, %v", moved, err)
	}
	if _, err := c.ListMovedOut(ctx, "IN", 31); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Fatalf("days out of range: err = %v, want 422", err)
	}
}

func TestProjectAgentAutoStartUnblockedOverHTTP(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	p, err := c.CreateProject(t.Context(), model.CreateProjectInput{Prefix: "MOD", Name: "Mod"})
	if err != nil || p.AgentAutoStartUnblocked {
		t.Fatalf("created = %+v, %v, want the setting off", p, err)
	}
	for _, on := range []bool{true, false} {
		if _, err := c.UpdateProject(t.Context(), "MOD", model.UpdateProjectInput{AgentAutoStartUnblocked: &on}); err != nil {
			t.Fatal(err)
		}
		got, err := c.GetProject(t.Context(), "MOD")
		if err != nil || got.AgentAutoStartUnblocked != on {
			t.Errorf("AgentAutoStartUnblocked = %+v, %v, want %v", got.AgentAutoStartUnblocked, err, on)
		}
	}
}
