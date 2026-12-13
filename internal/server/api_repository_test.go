package server_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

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
