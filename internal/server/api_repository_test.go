package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/client"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/repos"
	"github.com/ksoichiro/milepost/internal/server"
)

func TestCreateProjectRepository(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	root := filepath.Join(t.TempDir(), "repos")
	_, c := newTestServer(t, func(o *server.Options) { o.Repos = repos.New(root) })
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "REC", Name: "Records"}); err != nil {
		t.Fatal(err)
	}
	// The URL is checked before git runs.
	if _, err := c.CreateProjectRepository(ctx, "rec", model.CreateRepositoryInput{URL: "file:///etc"}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("file URL err = %v, want 422", err)
	}
	p, err := c.CreateProjectRepository(ctx, "rec", model.CreateRepositoryInput{})
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath == nil || *p.RepoPath != filepath.Join(root, "rec") || !p.RepoManaged || p.Integration != model.IntegrationLocalMerge {
		t.Fatalf("project = %+v", p)
	}
	if _, err := c.CreateProjectRepository(ctx, "REC", model.CreateRepositoryInput{}); apiStatus(t, err) != http.StatusConflict {
		t.Errorf("second create err = %v, want 409", err)
	}
}

func TestCreateProjectRepositoryUnconfigured(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t)
	ctx := context.Background()
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "REC", Name: "Records"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProjectRepository(ctx, "REC", model.CreateRepositoryInput{}); apiStatus(t, err) != http.StatusServiceUnavailable {
		t.Errorf("err = %v, want 503", err)
	}
}

// answerRepoJob takes the next repository job as the runner and reports out.
func answerRepoJob(t *testing.T, r *client.Runner, out model.RunnerJobReport) {
	t.Helper()
	got, err := r.Claim(t.Context(), claimOps, 30*time.Second)
	if err != nil || len(got.Jobs) != 1 || got.Jobs[0].Kind != model.RunnerJobRepoCreate {
		t.Errorf("claim = %+v, %v", got, err)
		return
	}
	out.ClaimToken = got.Jobs[0].ClaimToken
	if err := r.Report(t.Context(), got.Jobs[0].ID, out); err != nil {
		t.Error(err)
	}
}

func beatWithGit(starting bool) model.RunnerHeartbeat {
	b := beat(starting)
	b.Capabilities.Tools["git"] = model.RunnerTool{Found: true}
	return b
}

func TestCreateProjectRepositoryOnARunner(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "repos")
	ts, c := newTestServer(t, withServerToken, func(o *server.Options) { o.Repos = repos.New(root) })
	ctx := t.Context()
	r := connectRunner(t, ts.URL, c, "studio")
	if _, err := r.Heartbeat(ctx, beatWithGit(false)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDefaultRunners(ctx, []string{"studio"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "REC", Name: "Records"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProjectRepository(ctx, "REC", model.CreateRepositoryInput{URL: "file:///etc"}); apiStatus(t, err) != http.StatusUnprocessableEntity {
		t.Errorf("file URL err = %v, want 422", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		answerRepoJob(t, r, model.RunnerJobReport{Outcome: model.RunnerOutcomeSuccess, Result: json.RawMessage(`{"error":{"message":"/repos/rec exists already"}}`)})
	}()
	_, err := c.CreateProjectRepository(ctx, "rec", model.CreateRepositoryInput{})
	<-done
	if apiStatus(t, err) != http.StatusUnprocessableEntity || !strings.Contains(err.Error(), "/repos/rec exists already") {
		t.Fatalf("err = %v, want 422 with the reason of the runner", err)
	}
	p, err := c.GetProject(ctx, "REC")
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath != nil || p.Integration != model.IntegrationPR || p.RepoCreation == nil || p.RepoCreation.Error != "/repos/rec exists already" {
		t.Fatalf("project after the failure = %+v", p)
	}

	done = make(chan struct{})
	go func() {
		defer close(done)
		answerRepoJob(t, r, model.RunnerJobReport{Outcome: model.RunnerOutcomeSuccess, Result: json.RawMessage(`{"output":"/repos/rec"}`)})
	}()
	p, err = c.CreateProjectRepository(ctx, "rec", model.CreateRepositoryInput{})
	<-done
	if err != nil {
		t.Fatal(err)
	}
	want := model.RunnerPath{Runner: "studio", RepoPath: "/repos/rec"}
	if p.RepoPath != nil || p.RepoCreation != nil || p.Integration != model.IntegrationLocalMerge || !slices.Equal(p.RunnerPaths, []model.RunnerPath{want}) {
		t.Fatalf("project = %+v", p)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Errorf("the server made something in %s: %v", root, err)
	}
	if _, err := c.CreateProjectRepository(ctx, "REC", model.CreateRepositoryInput{}); apiStatus(t, err) != http.StatusConflict {
		t.Errorf("second create err = %v, want 409", err)
	}
}

// Without a runner that is online the call does not hang, and the list and the
// project tell what it waits for.
func TestCreateProjectRepositoryWaitsForARunner(t *testing.T) {
	t.Parallel()
	_, c := newTestServer(t, withServerToken)
	ctx := t.Context()
	if _, err := c.AddRunner(ctx, "studio"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetDefaultRunners(ctx, []string{"studio"}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject(ctx, model.CreateProjectInput{Prefix: "REC", Name: "Records"}); err != nil {
		t.Fatal(err)
	}
	p, err := c.CreateProjectRepository(ctx, "REC", model.CreateRepositoryInput{})
	if err != nil {
		t.Fatal(err)
	}
	waits := func(what string, got *model.RepoCreation) {
		t.Helper()
		if got == nil || got.State != model.RunnerJobWaiting || got.Runner != "studio" || got.Wait == nil || got.Wait.Reason == "" {
			t.Errorf("%s: repo_creation = %+v", what, got)
		}
	}
	waits("answer", p.RepoCreation)
	if p, err = c.GetProject(ctx, "REC"); err != nil {
		t.Fatal(err)
	}
	waits("project", p.RepoCreation)
	ps, err := c.ListProjects(ctx, false)
	if err != nil || len(ps) != 1 {
		t.Fatalf("projects = %+v, %v", ps, err)
	}
	waits("list", ps[0].RepoCreation)
	if _, err := c.CreateProjectRepository(ctx, "REC", model.CreateRepositoryInput{}); apiStatus(t, err) != http.StatusConflict {
		t.Errorf("second create err = %v, want 409", err)
	}
	if _, err := c.CancelRunnerJob(ctx, p.RepoCreation.JobID); err != nil {
		t.Fatal(err)
	}
	if p, err = c.GetProject(ctx, "REC"); err != nil || p.RepoCreation != nil {
		t.Errorf("after the cancel: %+v, %v", p, err)
	}
}
