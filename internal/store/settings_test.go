package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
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

func TestAgentDefaultsRoundTrip(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	got, err := s.AgentDefaults(ctx)
	if err != nil || got != (model.AgentDefaults{}) {
		t.Fatalf("unset = %+v, %v", got, err)
	}
	opus, high, plan := " opus ", "high", "plan"
	if err := s.SetAgentDefaults(ctx, "alice", model.AgentDefaultsPatch{Model: &opus, Effort: &high, Mode: &plan}); err != nil {
		t.Fatalf("SetAgentDefaults: %v", err)
	}
	if got, _ = s.AgentDefaults(ctx); got != (model.AgentDefaults{Model: "opus", Effort: "high", Mode: "plan"}) {
		t.Fatalf("stored = %+v", got)
	}
	// Absent fields stay, "" clears.
	empty := ""
	if err := s.SetAgentDefaults(ctx, "bob", model.AgentDefaultsPatch{Effort: &empty}); err != nil {
		t.Fatalf("SetAgentDefaults clear: %v", err)
	}
	if got, _ = s.AgentDefaults(ctx); got != (model.AgentDefaults{Model: "opus", Mode: "plan"}) {
		t.Fatalf("after clear = %+v", got)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM settings WHERE key = 'agent_effort'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("agent_effort rows = %d, %v", n, err)
	}
}

func TestSetAgentDefaultsInvalidWritesNothing(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	sonnet, bad := "sonnet", "huge"
	err := s.SetAgentDefaults(ctx, "alice", model.AgentDefaultsPatch{Model: &sonnet, Effort: &bad})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if got, _ := s.AgentDefaults(ctx); got != (model.AgentDefaults{}) {
		t.Fatalf("stored = %+v, want nothing", got)
	}
}

func TestRefineCheckModel(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if got, err := s.RefineCheckModel(ctx); err != nil || got != "" {
		t.Fatalf("unset = %q, %v", got, err)
	}
	if err := s.SetRefineCheckModel(ctx, "alice", " haiku "); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.RefineCheckModel(ctx); got != "haiku" {
		t.Fatalf("got %q, want haiku", got)
	}
	// The refine model is a separate key.
	if got, _ := s.RefineModel(ctx); got != "" {
		t.Fatalf("RefineModel = %q, want empty", got)
	}
	if err := s.SetRefineCheckModel(ctx, "alice", "  "); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB().QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("settings rows = %d, %v", n, err)
	}
	if err := s.SetRefineCheckModel(ctx, "alice", "-x"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}
