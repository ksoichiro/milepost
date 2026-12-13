package store

import (
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func setInbox(t *testing.T, s *Store, prefix string, on bool) (*model.Project, error) {
	t.Helper()
	return s.UpdateProject(t.Context(), "tester", prefix, model.UpdateProjectInput{Inbox: &on})
}

func TestInboxFlagMovesBetweenProjects(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustProject(t, s, "BBB")
	p, err := setInbox(t, s, "AAA", true)
	if err != nil || !p.Inbox {
		t.Fatalf("set AAA inbox = %+v, %v", p, err)
	}
	// Another project takes the flag; the old inbox loses it in the same write.
	if p, err := setInbox(t, s, "BBB", true); err != nil || !p.Inbox {
		t.Fatalf("set BBB inbox = %+v, %v", p, err)
	}
	a, err := s.GetProject(t.Context(), "AAA")
	if err != nil || a.Inbox {
		t.Fatalf("AAA after BBB took the flag = %+v, %v", a, err)
	}
	if p, err := setInbox(t, s, "BBB", false); err != nil || p.Inbox {
		t.Fatalf("clear BBB inbox = %+v, %v", p, err)
	}
}

func TestInboxRefusesRepoPath(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	dir := t.TempDir()
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RepoPath: &dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := setInbox(t, s, "AAA", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("inbox on a project with repo_path err = %v, want ErrInvalid", err)
	}
	// Clearing the path in the same request makes it allowed.
	empty, on := "", true
	if p, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RepoPath: &empty, Inbox: &on}); err != nil || !p.Inbox {
		t.Fatalf("inbox with repo_path cleared = %+v, %v", p, err)
	}
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{RepoPath: &dir}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("repo_path on the inbox err = %v, want ErrInvalid", err)
	}
	if _, err := s.SetProjectRepository(t.Context(), "tester", "AAA", dir, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("SetProjectRepository on the inbox err = %v, want ErrInvalid", err)
	}
}

func TestInboxRefusesArchive(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	if _, err := setInbox(t, s, "AAA", true); err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Archived: &yes}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("archive the inbox err = %v, want ErrInvalid", err)
	}
	if _, err := setInbox(t, s, "AAA", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProject(t.Context(), "tester", "AAA", model.UpdateProjectInput{Archived: &yes}); err != nil {
		t.Fatalf("archive after clearing the flag: %v", err)
	}
	// An archived project cannot become the inbox either.
	if _, err := setInbox(t, s, "AAA", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("inbox on an archived project err = %v, want ErrInvalid", err)
	}
}

func TestListProjectsPutsInboxFirst(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "AAA")
	mustProject(t, s, "ZZZ")
	if _, err := setInbox(t, s, "ZZZ", true); err != nil {
		t.Fatal(err)
	}
	ps, err := s.ListProjects(t.Context(), false)
	if err != nil || len(ps) != 2 || ps[0].Prefix != "ZZZ" {
		t.Fatalf("ListProjects = %+v, %v; want ZZZ first", ps, err)
	}
	sums, err := s.ListProjectSummaries(t.Context(), false)
	if err != nil || len(sums) != 2 || sums[0].Prefix != "ZZZ" || !sums[0].Inbox {
		t.Fatalf("ListProjectSummaries = %+v, %v; want ZZZ first", sums, err)
	}
}

func TestListMovedOut(t *testing.T) {
	t.Parallel()
	s := moveSetup(t) // AAA-1, AAA-2; BBB-1..3
	since := time.Now().Add(-time.Hour)
	mustMove(t, s, "AAA-1", "BBB") // BBB-4
	mustMove(t, s, "AAA-2", "BBB") // BBB-5
	// Moved back: in AAA again, so not listed.
	mustMove(t, s, "BBB-5", "AAA") // AAA-3
	got, err := s.ListMovedOut(t.Context(), "AAA", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].OldDisplayID != "AAA-1" || got[0].Task.DisplayID != "BBB-4" || got[0].Task.Prefix != "BBB" {
		t.Fatalf("ListMovedOut = %+v", got)
	}
	// Moved out a second time: one row, with the latest old ID.
	mustMove(t, s, "AAA-3", "BBB") // BBB-6
	got, err = s.ListMovedOut(t.Context(), "AAA", since)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].OldDisplayID != "AAA-3" || got[0].Task.DisplayID != "BBB-6" {
		t.Fatalf("ListMovedOut after a second move = %+v", got)
	}
	// Moves before since are left out.
	got, err = s.ListMovedOut(t.Context(), "AAA", time.Now().Add(time.Hour))
	if err != nil || len(got) != 0 {
		t.Fatalf("ListMovedOut in the future = %+v, %v", got, err)
	}
	if _, err := s.ListMovedOut(t.Context(), "NOPE", since); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project err = %v, want ErrNotFound", err)
	}
}

func TestExportImportCarriesInbox(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	mustProject(t, src, "AAA")
	mustProject(t, src, "BBB")
	if _, err := setInbox(t, src, "BBB", true); err != nil {
		t.Fatal(err)
	}
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), snap); err != nil {
		t.Fatal(err)
	}
	p, err := dst.GetProject(t.Context(), "BBB")
	if err != nil || !p.Inbox {
		t.Fatalf("imported BBB = %+v, %v; want the inbox", p, err)
	}

	// Two inboxes, or an inbox with a repository, are refused.
	for name, edit := range map[string]func(*model.Snapshot){
		"two inboxes": func(s *model.Snapshot) {
			for i := range s.Projects {
				s.Projects[i].Inbox = true
			}
		},
		"inbox with repo_path": func(s *model.Snapshot) {
			dir := t.TempDir()
			for i := range s.Projects {
				if s.Projects[i].Inbox {
					s.Projects[i].RepoPath = &dir
				}
			}
		},
	} {
		snap, err := src.Export(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		edit(snap)
		if err := newTestStore(t).Import(t.Context(), snap); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: Import = %v, want ErrInvalid", name, err)
		}
	}
}
