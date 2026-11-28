package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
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
