package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestSummaryCreateUpdateClear(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	tk := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a", Summary: ptr("  asked Bob about the plan  ")})
	if tk.Summary != "asked Bob about the plan" {
		t.Fatalf("created summary = %q", tk.Summary)
	}
	if plain := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "b"}); plain.Summary != "" {
		t.Errorf("default summary = %q", plain.Summary)
	}
	before := tk.UpdatedAt
	got := mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Summary: ptr("decided: use SQLite, it is one file")})
	if got.Summary != "decided: use SQLite, it is one file" || !got.UpdatedAt.After(before) {
		t.Errorf("updated = %q at %v (before %v)", got.Summary, got.UpdatedAt, before)
	}
	// An update that leaves the summary alone keeps it.
	if got = mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Title: ptr("a2")}); got.Summary != "decided: use SQLite, it is one file" {
		t.Errorf("summary after title update = %q", got.Summary)
	}
	if got = mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Summary: ptr("")}); got.Summary != "" {
		t.Errorf("cleared summary = %q", got.Summary)
	}
}

func TestSummaryActivityRow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Summary: ptr("waiting for Bob")})
	for _, a := range activityRows(t, s, "MOD-1") {
		if a.Field == "summary" {
			if strVal(a.OldValue) != "" || strVal(a.NewValue) != "waiting for Bob" {
				t.Errorf("activity = %q -> %q", strVal(a.OldValue), strVal(a.NewValue))
			}
			return
		}
	}
	t.Error("no summary activity row")
}

func TestSummaryValidation(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "a"})
	long := strings.Repeat("あ", 201)
	for name, v := range map[string]string{"newline": "a\nb", "carriage return": "a\rb", "too long": long} {
		if _, err := s.CreateTask(t.Context(), "me", "MOD", model.CreateTaskInput{Title: "x", Summary: ptr(v)}); !errors.Is(err, ErrInvalid) {
			t.Errorf("create %s: err = %v, want ErrInvalid", name, err)
		}
		if _, err := s.UpdateTask(t.Context(), "me", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Summary: ptr(v)}); !errors.Is(err, ErrInvalid) {
			t.Errorf("update %s: err = %v, want ErrInvalid", name, err)
		}
	}
	// 200 characters count by rune, not by byte.
	if _, err := s.UpdateTask(t.Context(), "me", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Summary: ptr(strings.Repeat("あ", 200))}); err != nil {
		t.Errorf("200 runes: %v", err)
	}
}

func TestSummaryIsSearchable(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "alpha", Summary: ptr("asked Quentin about pelicans")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "beta"})
	if got := hitIDs(searchIDs(t, s, "pelicans")); !sameIDs(got, []string{"MOD-1"}) {
		t.Errorf("create = %v", got)
	}
	mustUpdate(t, s, "MOD-2", model.UpdateTaskInput{Summary: ptr("decided on walruses")})
	if got := hitIDs(searchIDs(t, s, "walruses")); !sameIDs(got, []string{"MOD-2"}) {
		t.Errorf("update = %v", got)
	}
	mustUpdate(t, s, "MOD-1", model.UpdateTaskInput{Summary: ptr("")})
	if got := searchIDs(t, s, "pelicans"); len(got) != 0 {
		t.Errorf("cleared summary still found: %v", hitIDs(got))
	}
}

func TestExportImportCarriesSummary(t *testing.T) {
	t.Parallel()
	src := newTestStore(t)
	mustProject(t, src, "MOD")
	mustTask(t, src, "MOD", model.CreateTaskInput{Title: "a", Summary: ptr("kept across restore")})
	snap, err := src.Export(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var decoded model.Snapshot
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	dst := newTestStore(t)
	if err := dst.Import(t.Context(), &decoded); err != nil {
		t.Fatal(err)
	}
	got, err := dst.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil || got.Summary != "kept across restore" {
		t.Fatalf("summary after import = %+v, %v", got, err)
	}

	// A snapshot written before summaries existed restores as empty.
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, p := range raw["projects"].([]any) {
		for _, tk := range p.(map[string]any)["tasks"].([]any) {
			delete(tk.(map[string]any), "summary")
		}
	}
	old, _ := json.Marshal(raw)
	var oldSnap model.Snapshot
	if err := json.Unmarshal(old, &oldSnap); err != nil {
		t.Fatal(err)
	}
	dst2 := newTestStore(t)
	if err := dst2.Import(t.Context(), &oldSnap); err != nil {
		t.Fatal(err)
	}
	if got, err = dst2.GetTask(t.Context(), mustDisplayID(t, "MOD-1")); err != nil || got.Summary != "" {
		t.Errorf("old snapshot summary = %+v, %v", got, err)
	}
}

// The palette shows a title hit's snippet in place of the title, so the
// summary must not run into it.
func TestTitleSnippetLeavesTheSummaryOut(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "pelican survey", Summary: ptr("asked Quentin")})
	hits := searchIDs(t, s, "pelican")
	if len(hits) != 1 || strings.Contains(hits[0].Snippet, "Quentin") {
		t.Fatalf("hits = %+v, want one whose snippet is the title alone", hits)
	}
}
