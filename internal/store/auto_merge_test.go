package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestRecordAutoMergeMarksMergedItems(t *testing.T) {
	t.Parallel()
	s, _, _ := newReviewStore(t)
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, task.DisplayID)

	if err := s.RecordAutoMerge(t.Context(), id, reviewSHA); err != nil {
		t.Fatal(err)
	}
	// Recording twice is harmless.
	if err := s.RecordAutoMerge(t.Context(), id, reviewSHA); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAutoMerge(t.Context(), id, "not a sha"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("malformed sha: err = %v, want ErrInvalid", err)
	}
	got, err := s.ProjectMerged(t.Context(), "MOD", "2026-11-22", "2026-11-22", "")
	if err != nil {
		t.Fatal(err)
	}
	marks := map[string]bool{}
	for _, it := range got.Items {
		marks[it.SHA] = it.AutoMerged
	}
	if want := map[string]bool{reviewSHA: true, reviewSHA2: false}; !reflect.DeepEqual(marks, want) {
		t.Fatalf("auto_merged = %v, want %v", marks, want)
	}
}

func TestExportImportCarriesAutoMerges(t *testing.T) {
	t.Parallel()
	s, _, _ := newReviewStore(t)
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	if err := s.RecordAutoMerge(t.Context(), mustDisplayID(t, task.DisplayID), reviewSHA); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	merges := snap.Projects[0].AutoMerges
	if len(merges) != 1 || merges[0].MergeCommit != reviewSHA || merges[0].CreatedAt.IsZero() {
		t.Fatalf("exported = %+v", merges)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Projects[0].AutoMerges, merges) {
		t.Fatalf("re-exported = %+v, want %+v", got.Projects[0].AutoMerges, merges)
	}
	back.Projects[0].AutoMerges = append(back.Projects[0].AutoMerges, back.Projects[0].AutoMerges[0])
	if err := newTestStore(t).Import(t.Context(), &back); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate: err = %v, want ErrInvalid", err)
	}
}

func TestRecordOwnerMergeDropsReviewReasons(t *testing.T) {
	t.Parallel()
	s, _, _ := newReviewStore(t)
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	id := mustDisplayID(t, task.DisplayID)

	if err := s.RecordOwnerMerge(t.Context(), id, reviewSHA); err != nil {
		t.Fatal(err)
	}
	// Recording twice is harmless.
	if err := s.RecordOwnerMerge(t.Context(), id, reviewSHA); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordOwnerMerge(t.Context(), id, "not a sha"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("malformed sha: err = %v, want ErrInvalid", err)
	}
	if err := s.RecordAutoMerge(t.Context(), id, reviewSHA2); err != nil {
		t.Fatal(err)
	}
	got, err := s.ProjectMerged(t.Context(), "MOD", "2026-11-22", "2026-11-22", "")
	if err != nil {
		t.Fatal(err)
	}
	owner := map[string]bool{}
	reasons := map[string][]string{}
	for _, it := range got.Items {
		owner[it.SHA] = it.OwnerMerged
		reasons[it.SHA] = it.ReviewReasons
	}
	if want := map[string]bool{reviewSHA: true, reviewSHA2: false}; !reflect.DeepEqual(owner, want) {
		t.Fatalf("owner_merged = %v, want %v", owner, want)
	}
	if len(reasons[reviewSHA]) != 0 {
		t.Errorf("owner merge reasons = %v, want none", reasons[reviewSHA])
	}
	if r := reasons[reviewSHA2]; len(r) == 0 || r[0] != model.ReviewReasonAutoMerged {
		t.Errorf("auto merge reasons = %v, want auto_merged first", r)
	}
}

func TestReviewReasonsForOtherPaths(t *testing.T) {
	t.Parallel()
	got := reviewReasons(model.MergedItem{InstructionFiles: []string{"AGENTS.md"}})
	want := []string{model.ReviewReasonOutsideFinish, model.ReviewReasonNoTask, model.ReviewReasonInstruction}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reasons = %v, want %v", got, want)
	}
}

func TestOwnerMergesAreExcludedFromUnreviewedCount(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	s.SetGitState(&shaGit{shas: []string{"c1", "c2", "c3"}})
	repo := t.TempDir()
	if _, err := s.CreateProject(t.Context(), "me", model.CreateProjectInput{Prefix: "MOD", Name: "m", RepoPath: &repo}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO owner_merges (project_id, merge_commit, created_at)
		SELECT id, 'c1', ? FROM projects WHERE prefix = 'MOD'`, nowString()); err != nil {
		t.Fatal(err)
	}
	got, err := s.ListProjectSummaries(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].UnreviewedMergedCount != 2 {
		t.Fatalf("count = %d, want 2", got[0].UnreviewedMergedCount)
	}
}

func TestExportImportCarriesOwnerMerges(t *testing.T) {
	t.Parallel()
	s, _, _ := newReviewStore(t)
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	if err := s.RecordOwnerMerge(t.Context(), mustDisplayID(t, task.DisplayID), reviewSHA); err != nil {
		t.Fatal(err)
	}
	snap, err := s.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	merges := snap.Projects[0].OwnerMerges
	if len(merges) != 1 || merges[0].MergeCommit != reviewSHA {
		t.Fatalf("exported = %+v", merges)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var back model.Snapshot
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &back); err != nil {
		t.Fatal(err)
	}
	got, err := dst.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Projects[0].OwnerMerges, merges) {
		t.Fatalf("re-exported = %+v, want %+v", got.Projects[0].OwnerMerges, merges)
	}
	back.Projects[0].OwnerMerges = append(back.Projects[0].OwnerMerges, back.Projects[0].OwnerMerges[0])
	if err := newTestStore(t).Import(t.Context(), &back); !errors.Is(err, ErrInvalid) {
		t.Fatalf("duplicate: err = %v, want ErrInvalid", err)
	}
}
