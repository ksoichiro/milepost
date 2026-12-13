package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestSetProjectRepositoryInit(t *testing.T) {
	s := newTestStore(t)
	mustProject(t, s, "REC")
	dir := t.TempDir()
	p, err := s.SetProjectRepository(t.Context(), "tester", "REC", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath == nil || *p.RepoPath != dir || !p.RepoManaged || p.RepoCloneURL != "" {
		t.Errorf("project = %+v", p)
	}
	// No remote means nothing to open a pull request on.
	if p.Integration != model.IntegrationLocalMerge {
		t.Errorf("integration = %q, want local-merge", p.Integration)
	}
	// A second creation is refused: the project has a repository now.
	if _, err := s.SetProjectRepository(t.Context(), "tester", "REC", t.TempDir(), ""); !errors.Is(err, ErrConflict) {
		t.Errorf("second SetProjectRepository err = %v, want ErrConflict", err)
	}
}

func TestSetProjectRepositoryCloneKeepsIntegration(t *testing.T) {
	s := newTestStore(t)
	mustProject(t, s, "CLN")
	dir := t.TempDir()
	p, err := s.SetProjectRepository(t.Context(), "tester", "CLN", dir, "https://example.com/a/b.git")
	if err != nil {
		t.Fatal(err)
	}
	if !p.RepoManaged || p.RepoCloneURL != "https://example.com/a/b.git" || p.Integration != model.IntegrationPR {
		t.Errorf("project = %+v", p)
	}
	if _, err := s.SetProjectRepository(t.Context(), "tester", "NOPE", dir, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown project err = %v, want ErrNotFound", err)
	}
}

func TestSetProjectRepositoryRefusesProjectWithPath(t *testing.T) {
	s := newTestStore(t)
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: "HAS", Name: "has", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProjectRepository(t.Context(), "tester", "HAS", t.TempDir(), ""); !errors.Is(err, ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
}

func TestUpdateRepoPathClearsManaged(t *testing.T) {
	s := newTestStore(t)
	mustProject(t, s, "MNG")
	dir := t.TempDir()
	if _, err := s.SetProjectRepository(t.Context(), "tester", "MNG", dir, "git@example.com:a/b.git"); err != nil {
		t.Fatal(err)
	}
	// Saving the same path (the settings field autosaves) keeps the flags.
	p, err := s.UpdateProject(t.Context(), "tester", "MNG", model.UpdateProjectInput{RepoPath: &dir})
	if err != nil {
		t.Fatal(err)
	}
	if !p.RepoManaged || p.RepoCloneURL == "" {
		t.Errorf("same path cleared the flags: %+v", p)
	}
	other := t.TempDir()
	p, err = s.UpdateProject(t.Context(), "tester", "MNG", model.UpdateProjectInput{RepoPath: &other})
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoManaged || p.RepoCloneURL != "" {
		t.Errorf("new path kept the flags: %+v", p)
	}
}
