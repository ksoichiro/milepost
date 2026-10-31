package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestRefineModelUnsetIsEmpty(t *testing.T) {
	s := newTestStore(t)
	got, err := s.RefineModel(t.Context())
	if err != nil {
		t.Fatalf("RefineModel: %v", err)
	}
	if got != "" {
		t.Fatalf("RefineModel = %q, want empty", got)
	}
}

func TestSetRefineModelRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetRefineModel(ctx, "alice", " opus "); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	if got, _ := s.RefineModel(ctx); got != "opus" {
		t.Fatalf("RefineModel = %q, want opus", got)
	}
	if err := s.SetRefineModel(ctx, "bob", "sonnet"); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	if got, _ := s.RefineModel(ctx); got != "sonnet" {
		t.Fatalf("RefineModel = %q, want sonnet", got)
	}
	var by string
	if err := s.DB().QueryRow(`SELECT updated_by FROM settings WHERE key = 'refine_model'`).Scan(&by); err != nil {
		t.Fatalf("query: %v", err)
	}
	if by != "bob" {
		t.Fatalf("updated_by = %q, want bob", by)
	}
}

func TestSetRefineModelEmptyDeletes(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetRefineModel(ctx, "alice", "opus"); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	if err := s.SetRefineModel(ctx, "alice", "  "); err != nil {
		t.Fatalf("SetRefineModel empty: %v", err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("settings rows = %d, want 0", n)
	}
	if got, _ := s.RefineModel(ctx); got != "" {
		t.Fatalf("RefineModel = %q, want empty", got)
	}
}

func TestSetRefineModelInvalid(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetRefineModel(ctx, "alice", "opus"); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	err := s.SetRefineModel(ctx, "alice", "-x")
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if got, _ := s.RefineModel(ctx); got != "opus" {
		t.Fatalf("RefineModel = %q, want opus kept", got)
	}
}

func TestExportOmitsSettings(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.SetRefineModel(ctx, "alice", "opus"); err != nil {
		t.Fatalf("SetRefineModel: %v", err)
	}
	snap, err := s.Export(ctx)
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if strings.Contains(string(b), "refine_model") {
		t.Fatalf("export contains refine_model: %s", b)
	}
}

func TestPRWatchMinutes(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if got, err := s.PRWatchMinutes(ctx); err != nil || got != 30 {
		t.Fatalf("unset = %d, %v; want 30", got, err)
	}
	for _, n := range []int{0, 240} {
		if err := s.SetPRWatchMinutes(ctx, "me", n); err != nil {
			t.Fatalf("set %d: %v", n, err)
		}
		if got, err := s.PRWatchMinutes(ctx); err != nil || got != n {
			t.Errorf("got %d, %v; want %d", got, err, n)
		}
	}
	for _, n := range []int{-1, 241} {
		if err := s.SetPRWatchMinutes(ctx, "me", n); !errors.Is(err, ErrInvalid) {
			t.Errorf("set %d: err = %v, want ErrInvalid", n, err)
		}
	}
}
